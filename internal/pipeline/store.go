package pipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"time"
)

var ErrConflict = errors.New("same revision has different content")
var ErrBackpressure = errors.New("outbox capacity reached")

type Store struct {
	DB       *sql.DB
	Capacity int
}
type OutboxItem struct {
	Key      string
	Payload  []byte
	Attempts int
}

func Open(path string, capacity int) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
      CREATE TABLE IF NOT EXISTS revisions (event_key TEXT PRIMARY KEY, event_id TEXT NOT NULL, updated_ms INTEGER NOT NULL, digest TEXT NOT NULL, payload BLOB NOT NULL, origin TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS outbox (id INTEGER PRIMARY KEY AUTOINCREMENT, event_key TEXT NOT NULL UNIQUE REFERENCES revisions(event_key), payload BLOB NOT NULL, status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','published')), attempts INTEGER NOT NULL DEFAULT 0, next_attempt_ms INTEGER NOT NULL DEFAULT 0, stream_sequence INTEGER);
      CREATE INDEX IF NOT EXISTS outbox_pending ON outbox(status,next_attempt_ms,id);
      CREATE TABLE IF NOT EXISTS inbox (event_key TEXT PRIMARY KEY, digest TEXT NOT NULL, result TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS projection (event_id TEXT PRIMARY KEY, event_key TEXT NOT NULL, updated_ms INTEGER NOT NULL, payload BLOB NOT NULL, origin TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS deadletters (stream_sequence INTEGER PRIMARY KEY, body BLOB NOT NULL, reason TEXT NOT NULL, deliveries INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS redrives (stream_sequence INTEGER PRIMARY KEY REFERENCES deadletters(stream_sequence), event_key TEXT NOT NULL, digest TEXT NOT NULL, reason TEXT NOT NULL, original_sha256 TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS audit (id INTEGER PRIMARY KEY AUTOINCREMENT, operation TEXT NOT NULL, item_key TEXT NOT NULL, detail TEXT NOT NULL);
      PRAGMA foreign_keys=ON;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{DB: db, Capacity: capacity}, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// Ingest atomically records the immutable revision and its delivery obligation.
// One connection serializes SQLite transactions; a UNIQUE key protects restarts.
func (s *Store) Ingest(e Event) (bool, error) {
	body, err := Encode(e)
	if err != nil {
		return false, err
	}
	digest := Digest(body)
	tx, err := s.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var existing string
	err = tx.QueryRow("SELECT digest FROM revisions WHERE event_key=?", e.Key()).Scan(&existing)
	if err == nil {
		if existing != digest {
			return false, ErrConflict
		}
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var pending int
	if err = tx.QueryRow("SELECT COUNT(*) FROM outbox WHERE status='pending'").Scan(&pending); err != nil {
		return false, err
	}
	if pending >= s.Capacity {
		return false, ErrBackpressure
	}
	if _, err = tx.Exec("INSERT INTO revisions VALUES(?,?,?,?,?,?)", e.Key(), e.ID, e.Updated, digest, body, e.Origin); err != nil {
		return false, err
	}
	if _, err = tx.Exec("INSERT INTO outbox(event_key,payload) VALUES(?,?)", e.Key(), body); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) Next(now time.Time) (*OutboxItem, error) {
	item := &OutboxItem{}
	err := s.DB.QueryRow("SELECT event_key,payload,attempts FROM outbox WHERE status='pending' AND next_attempt_ms<=? ORDER BY id LIMIT 1", now.UnixMilli()).Scan(&item.Key, &item.Payload, &item.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

func (s *Store) Published(key string, sequence uint64) error {
	_, err := s.DB.Exec("UPDATE outbox SET status='published',stream_sequence=? WHERE event_key=?", sequence, key)
	return err
}

func (s *Store) Retry(key string, attempts int, now time.Time) error {
	shift := min(attempts, 6)
	delay := 100 * time.Millisecond * time.Duration(1<<shift)
	_, err := s.DB.Exec("UPDATE outbox SET attempts=attempts+1,next_attempt_ms=? WHERE event_key=? AND status='pending'", now.Add(delay).UnixMilli(), key)
	return err
}

// Apply commits the inbox marker and projection together, before the broker ACK.
func (s *Store) Apply(body []byte) (string, error) {
	e, err := Decode(body)
	if err != nil {
		return "", err
	}
	canonical, _ := Encode(e)
	digest := Digest(canonical)
	tx, err := s.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var oldDigest string
	err = tx.QueryRow("SELECT digest FROM inbox WHERE event_key=?", e.Key()).Scan(&oldDigest)
	if err == nil {
		if oldDigest != digest {
			return "", ErrConflict
		}
		return "duplicate", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var current int64
	err = tx.QueryRow("SELECT updated_ms FROM projection WHERE event_id=?", e.ID).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	result := "applied"
	if err == nil && current >= e.Updated {
		result = "stale"
	}
	if result == "applied" {
		_, err = tx.Exec("INSERT INTO projection VALUES(?,?,?,?,?) ON CONFLICT(event_id) DO UPDATE SET event_key=excluded.event_key,updated_ms=excluded.updated_ms,payload=excluded.payload,origin=excluded.origin", e.ID, e.Key(), e.Updated, canonical, e.Origin)
		if err != nil {
			return "", err
		}
	}
	if _, err = tx.Exec("INSERT INTO inbox VALUES(?,?,?)", e.Key(), digest, result); err != nil {
		return "", err
	}
	if _, err = tx.Exec("INSERT INTO audit(operation,item_key,detail) VALUES('projection',?,?)", e.Key(), result); err != nil {
		return "", err
	}
	return result, tx.Commit()
}

func (s *Store) Quarantine(sequence uint64, body []byte, reason string, deliveries uint64) error {
	_, err := s.DB.Exec("INSERT INTO deadletters VALUES(?,?,?,?) ON CONFLICT(stream_sequence) DO UPDATE SET deliveries=MAX(deliveries,excluded.deliveries)", sequence, body, reason, deliveries)
	return err
}

// Redrive keeps the original poison body and adds a reviewed correction to the outbox.
// A receipt makes retrying the operator command safe after a lost response.
func (s *Store) Redrive(sequence uint64, expectedHash string, corrected Event, reason string) (bool, error) {
	if len(reason) < 8 || len(reason) > 1000 {
		return false, errors.New("review reason must contain 8 to 1000 characters")
	}
	body, err := Encode(corrected)
	if err != nil {
		return false, err
	}
	digest := Digest(body)
	tx, err := s.DB.BeginTx(context.Background(), nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var original []byte
	if err := tx.QueryRow("SELECT body FROM deadletters WHERE stream_sequence=?", sequence).Scan(&original); err != nil {
		return false, err
	}
	if Digest(original) != expectedHash {
		return false, errors.New("reviewed poison hash does not match")
	}
	var priorKey, priorDigest string
	err = tx.QueryRow("SELECT event_key,digest FROM redrives WHERE stream_sequence=?", sequence).Scan(&priorKey, &priorDigest)
	if err == nil {
		if priorKey != corrected.Key() || priorDigest != digest {
			return false, ErrConflict
		}
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var existingDigest string
	err = tx.QueryRow("SELECT digest FROM revisions WHERE event_key=?", corrected.Key()).Scan(&existingDigest)
	if err == nil && existingDigest != digest {
		return false, ErrConflict
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		var pending int
		if err := tx.QueryRow("SELECT COUNT(*) FROM outbox WHERE status='pending'").Scan(&pending); err != nil {
			return false, err
		}
		if pending >= s.Capacity {
			return false, ErrBackpressure
		}
		if _, err := tx.Exec("INSERT INTO revisions VALUES(?,?,?,?,?,?)", corrected.Key(), corrected.ID, corrected.Updated, digest, body, corrected.Origin); err != nil {
			return false, err
		}
		if _, err := tx.Exec("INSERT INTO outbox(event_key,payload) VALUES(?,?)", corrected.Key(), body); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec("INSERT INTO redrives VALUES(?,?,?,?,?)", sequence, corrected.Key(), digest, reason, expectedHash); err != nil {
		return false, err
	}
	if _, err := tx.Exec("INSERT INTO audit(operation,item_key,detail) VALUES('reviewed-redrive',?,?)", corrected.Key(), reason); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) Counts() map[string]int {
	result := map[string]int{}
	queries := map[string]string{
		"revisions":        "SELECT COUNT(*) FROM revisions",
		"pending":          "SELECT COUNT(*) FROM outbox WHERE status='pending'",
		"published":        "SELECT COUNT(*) FROM outbox WHERE status='published'",
		"inbox":            "SELECT COUNT(*) FROM inbox",
		"projected":        "SELECT COUNT(*) FROM projection",
		"real_projected":   "SELECT COUNT(*) FROM projection WHERE origin='usgs'",
		"deadletters":      "SELECT COUNT(*) FROM deadletters",
		"redrives":         "SELECT COUNT(*) FROM redrives",
		"stale":            "SELECT COUNT(*) FROM inbox WHERE result='stale'",
		"publish_failures": "SELECT COALESCE(SUM(attempts),0) FROM outbox",
	}
	for name, query := range queries {
		var value int
		if err := s.DB.QueryRow(query).Scan(&value); err != nil {
			panic(err)
		}
		result[name] = value
	}
	return result
}

func (s *Store) Events() ([]Event, error) {
	rows, err := s.DB.Query("SELECT payload FROM projection ORDER BY updated_ms DESC,event_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		e, err := Decode(body)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) Deadletters() ([]map[string]any, error) {
	rows, err := s.DB.Query("SELECT stream_sequence,body,reason,deliveries,EXISTS(SELECT 1 FROM redrives WHERE redrives.stream_sequence=deadletters.stream_sequence) FROM deadletters ORDER BY stream_sequence")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []map[string]any{}
	for rows.Next() {
		var seq, deliveries int
		var redriven bool
		var body []byte
		var reason string
		if err := rows.Scan(&seq, &body, &reason, &deliveries, &redriven); err != nil {
			return nil, err
		}
		result = append(result, map[string]any{"stream_sequence": seq, "body": string(body), "reason": reason, "deliveries": deliveries, "redriven": redriven, "original_sha256": Digest(body)})
	}
	return result, rows.Err()
}

func (s *Store) ProjectionDigest() (string, error) {
	events, err := s.Events()
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(events)
	if err != nil {
		return "", fmt.Errorf("projection serialization: %w", err)
	}
	return Digest(body), nil
}
