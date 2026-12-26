package plugin

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// ProtocolVersion is the version of the stdio plugin wire protocol. Plugins
// and snc must agree on it; it is also recorded in plugin repository catalogs.
const ProtocolVersion = 1

// Request is the JSON document passed to a plugin process via the
// SNC_REQUEST_B64 environment variable.
type Request struct {
	ProtocolVersion int            `json:"protocolVersion"`
	Node            string         `json:"node"`
	Profile         Profile        `json:"profile"`
	Duration        time.Duration  `json:"duration"`
	Options         map[string]any `json:"options,omitempty"`
	RunID           string         `json:"runId,omitempty"`
	IsControl       bool           `json:"isControl,omitempty"`
	// Operation selects the pairwise plugin mode: "" / collect (default),
	// server or client. Pair carries the directed test for client mode.
	Operation string    `json:"operation,omitempty"`
	Pair      *PairTest `json:"pair,omitempty"`
}

// EventType names the NDJSON events a plugin process writes to stdout.
type EventType string

const (
	EventMetric   EventType = "metric"
	EventLabel    EventType = "label"
	EventEvidence EventType = "evidence"
	EventLog      EventType = "log"
	EventResult   EventType = "result"
	EventError    EventType = "error"
	EventReady    EventType = "ready"
)

// Event is one line of the plugin process stdout stream.
type Event struct {
	Type    EventType `json:"type"`
	Metric  string    `json:"metric,omitempty"`
	Value   float64   `json:"value,omitempty"`
	Key     string    `json:"key,omitempty"`
	Text    string    `json:"text,omitempty"`
	Message string    `json:"message,omitempty"`
	Data    *Data     `json:"data,omitempty"`
}

// EncodeRequest serializes req to base64(JSON) for the SNC_REQUEST_B64 env var.
func EncodeRequest(req Request) (string, error) {
	if req.ProtocolVersion == 0 {
		req.ProtocolVersion = ProtocolVersion
	}
	b, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// DecodeRequest decodes the SNC_REQUEST_B64 value.
func DecodeRequest(s string) (Request, error) {
	var req Request
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return req, fmt.Errorf("decode SNC_REQUEST_B64: %w", err)
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, fmt.Errorf("parse plugin request: %w", err)
	}
	if req.ProtocolVersion != ProtocolVersion {
		return req, fmt.Errorf("plugin protocol version %d is not supported (want %d)", req.ProtocolVersion, ProtocolVersion)
	}
	return req, nil
}
