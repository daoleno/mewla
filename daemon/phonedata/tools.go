package phonedata

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Tool is one question an agent may ask about a kind: read only.
type Tool struct {
	Kind        string
	Name        string
	Description string
	InputSchema json.RawMessage
	run         func(m *Manager, ctx context.Context, args map[string]any) (any, error)
}

// tools holds each kind's tool, by kind.
var tools map[string]Tool

func init() {
	tools = map[string]Tool{KindHealth: healthTool()}
}

// Tools returns the tools of the kinds named, in the order given.
func Tools(kinds []string) []Tool {
	var list []Tool
	for _, kind := range kinds {
		if t, ok := tools[kind]; ok {
			list = append(list, t)
		}
	}
	return list
}

// CallBudget bounds a whole call: the phone may have to be woken first.
const CallBudget = wakeWait + answerWait + 5*time.Second

// Invoke runs one tool for an agent.
func (m *Manager) Invoke(ctx context.Context, name string, args map[string]any) ([]byte, error) {
	for _, t := range tools {
		if t.Name == name {
			ctx, cancel := context.WithTimeout(ctx, m.opts.WakeWait+m.opts.AnswerWait+5*time.Second)
			defer cancel()
			out, err := t.run(m, ctx, args)
			if err != nil {
				return nil, err
			}
			return json.Marshal(out)
		}
	}
	return nil, fmt.Errorf("no tool %q for phone data", name)
}
