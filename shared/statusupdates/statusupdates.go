package statusupdates

import (
	"encoding/json"
	"os"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/yassinebenameur/probara/shared/natsconn"
)

const (
	defaultSubject = "statuspage.updates"
	subjectEnvVar  = "STATUSPAGE_UPDATES_SUBJECT"
)

// EventStatusPageAccessChanged is published (with StatusPageID) when a page's
// visibility or visitor password changes or one of its kiosk tokens is
// revoked. Besides refreshing the render cache like any page event, it makes
// the status-page service close the page's open live streams so each
// reconnects through the access gate.
const EventStatusPageAccessChanged = "status_page_access_changed"

// Event represents a status page update signal.
type Event struct {
	Type         string    `json:"type"`
	MonitorID    string    `json:"monitor_id,omitempty"`
	StatusPageID string    `json:"status_page_id,omitempty"`
	TenantID     string    `json:"tenant_id,omitempty"`
	Timestamp    time.Time `json:"timestamp"`
}

// SubjectFromEnv returns the configured subject or the default.
func SubjectFromEnv() string {
	if value := os.Getenv(subjectEnvVar); value != "" {
		return value
	}
	return defaultSubject
}

// Publisher publishes status update events to NATS (core).
type Publisher struct {
	nc      *nats.Conn
	subject string
}

// NewPublisher creates a new publisher using the env-configured subject.
func NewPublisher(natsURL string) (*Publisher, error) {
	return NewPublisherWithSubject(natsURL, SubjectFromEnv())
}

// NewPublisherWithSubject creates a new publisher with the given subject.
func NewPublisherWithSubject(natsURL, subject string) (*Publisher, error) {
	nc, err := natsconn.Connect(natsURL)
	if err != nil {
		return nil, err
	}
	return &Publisher{nc: nc, subject: subject}, nil
}

// Publish sends an event to the configured subject.
func (p *Publisher) Publish(event Event) error {
	if p == nil || p.nc == nil {
		return nil
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return p.nc.Publish(p.subject, data)
}

// Close closes the underlying NATS connection.
func (p *Publisher) Close() {
	if p == nil || p.nc == nil {
		return
	}
	p.nc.Close()
}

// Subscriber receives status update events from NATS (core).
type Subscriber struct {
	nc      *nats.Conn
	subject string
}

// NewSubscriber creates a new subscriber using the env-configured subject.
func NewSubscriber(natsURL string) (*Subscriber, error) {
	return NewSubscriberWithSubject(natsURL, SubjectFromEnv())
}

// NewSubscriberWithSubject creates a new subscriber with the given subject.
func NewSubscriberWithSubject(natsURL, subject string) (*Subscriber, error) {
	nc, err := natsconn.Connect(natsURL)
	if err != nil {
		return nil, err
	}
	return &Subscriber{nc: nc, subject: subject}, nil
}

// Subscribe registers a handler for status update events.
func (s *Subscriber) Subscribe(handler func(Event)) (*nats.Subscription, error) {
	if s == nil || s.nc == nil {
		return nil, nil
	}
	return s.nc.Subscribe(s.subject, func(msg *nats.Msg) {
		var event Event
		if err := json.Unmarshal(msg.Data, &event); err != nil {
			return
		}
		handler(event)
	})
}

// Close closes the underlying NATS connection.
func (s *Subscriber) Close() {
	if s == nil || s.nc == nil {
		return
	}
	s.nc.Close()
}
