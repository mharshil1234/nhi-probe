package event

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestMarshalUnmarshal(t *testing.T) {
	timestamp := time.Date(2026, time.November, 13, 10, 30, 0, 0, time.UTC)
	tests := []struct {
		name  string
		event Event
	}{
		{
			name: "complete event",
			event: Event{
				TS:         timestamp,
				Source:     "audit",
				Session:    "session-1",
				Span:       "span-2",
				ParentSpan: "span-1",
				Agent:      "agent-1",
				Kind:       "tool_call",
				Target:     "database",
				NHI:        "a1b2c3d4e5f6",
			},
		},
		{
			name:  "zero value event",
			event: Event{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.event)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}

			got, err := Unmarshal(data)
			if err != nil {
				t.Fatalf("Unmarshal() error = %v", err)
			}
			if !got.TS.Equal(tt.event.TS) || got.Source != tt.event.Source || got.Session != tt.event.Session || got.Span != tt.event.Span || got.ParentSpan != tt.event.ParentSpan || got.Agent != tt.event.Agent || got.Kind != tt.event.Kind || got.Target != tt.event.Target || got.NHI != tt.event.NHI {
				t.Errorf("round trip = %+v, want %+v", got, tt.event)
			}

			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatalf("decode JSON fields: %v", err)
			}
			for _, field := range []string{"ts", "source", "session", "span", "parent_span", "agent", "kind", "target", "nhi"} {
				if _, ok := fields[field]; !ok {
					t.Errorf("JSON missing field %q", field)
				}
			}
		})
	}
}

func TestUnmarshalInvalidJSON(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "malformed", data: []byte(`{"ts":`)},
		{name: "invalid timestamp", data: []byte(`{"ts":"not-a-time"}`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Unmarshal(tt.data); err == nil {
				t.Fatal("Unmarshal() error = nil, want error")
			}
		})
	}
}

func TestMarshalJSONFields(t *testing.T) {
	got, err := Marshal(Event{Source: "audit"})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	want := []byte(`{"ts":"0001-01-01T00:00:00Z","source":"audit","session":"","span":"","parent_span":"","agent":"","kind":"","target":"","nhi":""}`)
	if !bytes.Equal(got, want) {
		t.Errorf("Marshal() = %s, want %s", got, want)
	}
}

func FuzzUnmarshalRoundTrips(f *testing.F) {
	f.Add([]byte(`{"ts":"2026-11-14T15:23:57.34Z","source":"adk-trace","session":"s-91","span":"p-7","parent_span":"p-3","agent":"coder_agent","kind":"tool_call","target":"mcp:github/issue_write","nhi":"a1b2c3"}`))
	f.Add([]byte(`{"ts":"2026-11-14T18:50:09Z","nhis":["a","b"]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`[`))

	f.Fuzz(func(t *testing.T, data []byte) {
		first, err := Unmarshal(data)
		if err != nil {
			return
		}
		encoded, err := Marshal(first)
		if err != nil {
			return
		}
		second, err := Unmarshal(encoded)
		if err != nil {
			t.Fatalf("re-decoding our own encoding failed: %v\n%s", err, encoded)
		}
		if !first.TS.Equal(second.TS) {
			t.Fatalf("timestamp changed across a round trip: %v -> %v", first.TS, second.TS)
		}
		first.TS, second.TS = time.Time{}, time.Time{}
		if len(first.NHIs) == 0 {
			first.NHIs = nil
		}
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("event changed across a round trip:\n%+v\n%+v", first, second)
		}
	})
}
