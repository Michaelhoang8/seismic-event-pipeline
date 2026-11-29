package pipeline

import (
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

const Stream = "SEISMIC"
const Subject = "seismic.events"

type Broker struct {
	Connection *nats.Conn
	JS         nats.JetStreamContext
}

func Connect(url string) (*Broker, error) {
	connection, err := nats.Connect(url, nats.Timeout(500*time.Millisecond), nats.NoReconnect())
	if err != nil {
		return nil, err
	}
	js, err := connection.JetStream(nats.MaxWait(600 * time.Millisecond))
	if err != nil {
		connection.Close()
		return nil, err
	}
	return &Broker{Connection: connection, JS: js}, nil
}

func (b *Broker) Close() { b.Connection.Close() }

func (b *Broker) Ensure() error {
	_, err := b.JS.StreamInfo(Stream)
	if err == nil {
		return nil
	}
	if !errors.Is(err, nats.ErrStreamNotFound) {
		return err
	}
	_, err = b.JS.AddStream(&nats.StreamConfig{Name: Stream, Subjects: []string{Subject}, Storage: nats.FileStorage, Retention: nats.LimitsPolicy, MaxMsgs: 50000, MaxBytes: 64 << 20, Discard: nats.DiscardNew, Duplicates: time.Hour})
	return err
}

// DispatchOne deliberately separates broker ACK from the local published flag.
// mark=false is a fault-injection hook for the publish-before-mark crash window.
func DispatchOne(s *Store, b *Broker, mark bool) (bool, *nats.PubAck, error) {
	item, err := s.Next(time.Now())
	if err != nil || item == nil {
		return false, nil, err
	}
	if b == nil {
		if err := s.Retry(item.Key, item.Attempts, time.Now()); err != nil {
			return false, nil, err
		}
		return false, nil, errors.New("broker unavailable; revision retained in outbox")
	}
	ack, err := b.JS.Publish(Subject, item.Payload, nats.MsgId(item.Key))
	if err != nil {
		if retryErr := s.Retry(item.Key, item.Attempts, time.Now()); retryErr != nil {
			return false, nil, fmt.Errorf("publish: %v; retry persistence: %w", err, retryErr)
		}
		return false, nil, err
	}
	if mark {
		if err := s.Published(item.Key, ack.Sequence); err != nil {
			return false, ack, err
		}
	}
	return true, ack, nil
}

type Consumer struct {
	Subscription *nats.Subscription
	Store        *Store
}

func NewConsumer(b *Broker, s *Store, name string) (*Consumer, error) {
	sub, err := b.JS.PullSubscribe(Subject, name, nats.BindStream(Stream), nats.ManualAck(), nats.AckWait(250*time.Millisecond), nats.MaxAckPending(32), nats.MaxDeliver(-1))
	if err != nil {
		return nil, err
	}
	return &Consumer{Subscription: sub, Store: s}, nil
}

// ReadOne acknowledges only after either the inbox/projection or quarantine is durable.
// acknowledge=false simulates a process exit after SQLite commit but before ACK.
func (c *Consumer) ReadOne(acknowledge bool) (string, error) {
	messages, err := c.Subscription.Fetch(1, nats.MaxWait(100*time.Millisecond))
	if errors.Is(err, nats.ErrTimeout) {
		return "idle", nil
	}
	if err != nil {
		return "", err
	}
	message := messages[0]
	meta, err := message.Metadata()
	if err != nil {
		return "", err
	}
	result, applyErr := c.Store.Apply(message.Data)
	if applyErr != nil {
		// Validation failures are permanent. Retry twice to record redelivery before quarantine.
		// SQLite infrastructure failures must not be mistaken for bad data.
		_, validationErr := Decode(message.Data)
		permanent := validationErr != nil || errors.Is(applyErr, ErrConflict)
		if !permanent {
			_ = message.NakWithDelay(100 * time.Millisecond)
			return "", applyErr
		}
		if meta.NumDelivered < 3 {
			if err := message.NakWithDelay(25 * time.Millisecond); err != nil {
				return "", err
			}
			return "retry", nil
		}
		if err := c.Store.Quarantine(meta.Sequence.Stream, message.Data, applyErr.Error(), meta.NumDelivered); err != nil {
			return "", err
		}
		if acknowledge {
			if err := message.AckSync(); err != nil {
				return "", err
			}
		}
		return "quarantined", nil
	}
	if acknowledge {
		if err := message.AckSync(); err != nil {
			return "", err
		}
	}
	return result, nil
}

func Drain(s *Store, b *Broker, name string) (map[string]int, error) {
	result := map[string]int{}
	deadline := time.Now().Add(10 * time.Second)
	for {
		sent, ack, err := DispatchOne(s, b, true)
		if err != nil {
			return result, err
		}
		if !sent {
			if s.Counts()["pending"] == 0 {
				break
			}
			if time.Now().After(deadline) {
				return result, fmt.Errorf("drain incomplete: %d pending revisions remain in backoff", s.Counts()["pending"])
			}
			time.Sleep(25 * time.Millisecond)
			continue
		}
		result["published"]++
		if ack.Duplicate {
			result["broker_duplicates"]++
		}
	}
	consumer, err := NewConsumer(b, s, name)
	if err != nil {
		return result, err
	}
	idle := 0
	for idle < 4 {
		outcome, err := consumer.ReadOne(true)
		if err != nil {
			return result, err
		}
		if outcome == "idle" {
			idle++
			continue
		}
		idle = 0
		result[outcome]++
	}
	return result, nil
}
