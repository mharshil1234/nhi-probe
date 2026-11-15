package event

import (
	"encoding/json"
	"fmt"
	"time"
)

type Event struct {
	TS         time.Time `json:"ts"`
	Source     string    `json:"source"`
	Session    string    `json:"session"`
	Span       string    `json:"span"`
	ParentSpan string    `json:"parent_span"`
	Agent      string    `json:"agent"`
	Kind       string    `json:"kind"`
	Target     string    `json:"target"`
	NHI        string    `json:"nhi"`
	NHIs       []string  `json:"nhis,omitempty"`
}

func Marshal(e Event) ([]byte, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("marshal event: %w", err)
	}
	return data, nil
}

func Unmarshal(data []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(data, &e); err != nil {
		return Event{}, fmt.Errorf("unmarshal event: %w", err)
	}
	return e, nil
}
