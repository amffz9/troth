package shell

import "testing"

// D4: a second copy started while the first is still starting is not
// forgotten: its request is carried out once, when the window is ready.
func TestD4EarlyActivationIsRemembered(t *testing.T) {
	var activation Activation
	count := 0
	bring := func() { count++ }

	activation.Request()
	activation.Request()
	activation.ready(bring)
	if count != 1 {
		t.Fatalf("two early requests brought the window forward %d times, want once", count)
	}
	activation.Request()
	if count != 2 {
		t.Fatalf("a request to a ready window: %d, want 2", count)
	}

	// Without an early request, getting ready does nothing by itself.
	var quiet Activation
	quiet.ready(func() { t.Error("the window came forward without a request") })
}
