package adapter

import (
	"context"

	"github.com/mharshil1234/nhi-probe/internal/event"
)

type Source interface {
	Name() string
	Events(ctx context.Context, emit func(event.Event) error) error
}

const (
	KindToolCall   = "tool_call"
	KindDelegation = "delegation"
	KindAgentStart = "agent_start"
)
