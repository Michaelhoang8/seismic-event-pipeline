package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Event struct {
	ID        string   `json:"id"`
	Updated   int64    `json:"updated_ms"`
	Occurred  int64    `json:"occurred_ms"`
	Longitude float64  `json:"longitude"`
	Latitude  float64  `json:"latitude"`
	DepthKM   float64  `json:"depth_km"`
	Magnitude *float64 `json:"magnitude"`
	Place     string   `json:"place"`
	Type      string   `json:"type"`
	SourceURL string   `json:"source_url"`
	Origin    string   `json:"origin"`
}

type Envelope struct {
	Schema int   `json:"schema_version"`
	Event  Event `json:"event"`
}

func (e Event) Key() string { return fmt.Sprintf("%s:%d", e.ID, e.Updated) }

func (e Event) Validate() error {
	if len(e.ID) == 0 || len(e.ID) > 100 || strings.ContainsAny(e.ID, " \t\r\n:") {
		return errors.New("invalid event identifier")
	}
	if e.Updated <= 0 || e.Occurred <= 0 {
		return errors.New("timestamps must be positive milliseconds")
	}
	if math.IsNaN(e.Latitude) || math.IsInf(e.Latitude, 0) || e.Latitude < -90 || e.Latitude > 90 {
		return errors.New("invalid latitude")
	}
	if math.IsNaN(e.Longitude) || math.IsInf(e.Longitude, 0) || e.Longitude < -180 || e.Longitude > 180 {
		return errors.New("invalid longitude")
	}
	if math.IsNaN(e.DepthKM) || math.IsInf(e.DepthKM, 0) {
		return errors.New("invalid depth")
	}
	if e.Magnitude != nil && (math.IsNaN(*e.Magnitude) || math.IsInf(*e.Magnitude, 0)) {
		return errors.New("invalid magnitude")
	}
	if e.Origin != "usgs" && e.Origin != "fault-fixture" {
		return errors.New("unknown origin")
	}
	if len(e.Place) > 1000 || len(e.SourceURL) > 1000 {
		return errors.New("oversized descriptive field")
	}
	if len(e.Type) == 0 || len(e.Type) > 64 {
		return errors.New("event type must contain 1 to 64 bytes")
	}
	if e.Origin == "usgs" && !strings.HasPrefix(e.SourceURL, "https://earthquake.usgs.gov/") {
		return errors.New("unexpected USGS source URL")
	}
	return nil
}

func Encode(e Event) ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(Envelope{Schema: 1, Event: e})
	if err != nil {
		return nil, err
	}
	if len(body) > 16*1024 {
		return nil, errors.New("event exceeds 16 KiB")
	}
	return body, nil
}

func Decode(body []byte) (Event, error) {
	if len(body) > 16*1024 {
		return Event{}, errors.New("event exceeds 16 KiB")
	}
	var envelope Envelope
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		return Event{}, fmt.Errorf("decode: %w", err)
	}
	if envelope.Schema != 1 {
		return Event{}, fmt.Errorf("unsupported schema version %d", envelope.Schema)
	}
	var wire struct {
		Event map[string]json.RawMessage `json:"event"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return Event{}, err
	}
	for _, key := range []string{"latitude", "longitude", "depth_km", "updated_ms", "occurred_ms"} {
		value, present := wire.Event[key]
		if !present || string(value) == "null" {
			return Event{}, fmt.Errorf("required numeric field %s is missing or null", key)
		}
	}
	if err := envelope.Event.Validate(); err != nil {
		return Event{}, err
	}
	// A second JSON value is never part of the one-envelope wire contract.
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Event{}, errors.New("trailing JSON content")
	}
	return envelope.Event, nil
}

func Digest(body []byte) string { sum := sha256.Sum256(body); return hex.EncodeToString(sum[:]) }

func LoadFeed(path string) ([]Event, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	manifestBytes, err := os.ReadFile(filepath.Join(filepath.Dir(path), "source-manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("source manifest: %w", err)
	}
	var manifest struct {
		SHA256   string `json:"sha256"`
		Features int    `json:"features"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, err
	}
	if Digest(raw) != manifest.SHA256 {
		return nil, errors.New("source SHA-256 does not match reviewed manifest")
	}
	var feed struct {
		Features []struct {
			ID         string `json:"id"`
			Properties struct {
				Updated   int64    `json:"updated"`
				Time      int64    `json:"time"`
				Magnitude *float64 `json:"mag"`
				Place     string   `json:"place"`
				Type      string   `json:"type"`
				URL       string   `json:"url"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []*float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(raw, &feed); err != nil {
		return nil, err
	}
	if len(feed.Features) != manifest.Features {
		return nil, errors.New("source feature count does not match manifest")
	}
	result := make([]Event, 0, len(feed.Features))
	for _, f := range feed.Features {
		if len(f.Geometry.Coordinates) != 3 {
			return nil, fmt.Errorf("%s: invalid coordinate count", f.ID)
		}
		for _, coordinate := range f.Geometry.Coordinates {
			if coordinate == nil {
				return nil, fmt.Errorf("%s: null coordinate", f.ID)
			}
		}
		e := Event{ID: f.ID, Updated: f.Properties.Updated, Occurred: f.Properties.Time, Magnitude: f.Properties.Magnitude, Place: f.Properties.Place, Type: f.Properties.Type, SourceURL: f.Properties.URL, Longitude: *f.Geometry.Coordinates[0], Latitude: *f.Geometry.Coordinates[1], DepthKM: *f.Geometry.Coordinates[2], Origin: "usgs"}
		if err := e.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", f.ID, err)
		}
		result = append(result, e)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Occurred == result[j].Occurred {
			return result[i].ID < result[j].ID
		}
		return result[i].Occurred < result[j].Occurred
	})
	if len(result) == 0 {
		return nil, errors.New("empty source feed")
	}
	return result, nil
}
