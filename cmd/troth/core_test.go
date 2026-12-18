package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	m "troth/internal/model"
)

// Every engine the connection form offers has an adapter in the program. An
// adapter checks the profile first, so an empty profile of each engine is
// refused by that engine's own check, never by "this version cannot connect".
func TestEveryEngineHasAnAdapter(t *testing.T) {
	adapter := adapters()
	for _, engine := range m.Engines() {
		_, err := adapter.Open(context.Background(), m.Profile{Engine: engine.ID}, "")
		var refused *m.Error
		if err == nil || !errors.As(err, &refused) {
			t.Fatalf("%s: an empty profile was not refused: %v", engine.ID, err)
		}
		if strings.Contains(refused.Message, "this version cannot connect") {
			t.Errorf("%s has no adapter: %s", engine.ID, refused.Message)
		}
	}
}
