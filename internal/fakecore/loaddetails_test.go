package fakecore

import (
	"context"
	"strings"
	"testing"
	"time"

	"troth/internal/api"
	m "troth/internal/model"
)

// The demo reads all details as the real core does: what is held is skipped,
// what has a scripted problem counts as failed, and the rest goes on.
func TestLoadDetailsOfTheDemo(t *testing.T) {
	fake := newFake()
	ctx := context.Background()

	first, err := fake.LoadDetails(ctx, "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}
	second, err := fake.LoadDetails(ctx, "p-billing", "p-billing/billing")
	if err != nil {
		t.Fatal(err)
	}

	if first.Read == 0 || first.AlreadyHeld == 0 || first.Failed == 0 || first.Read+first.AlreadyHeld+first.Failed != first.Listed {
		t.Errorf("the first came to %+v", first)
	}
	want := api.DetailsLoaded{Listed: first.Listed, AlreadyHeld: first.Read + first.AlreadyHeld, Failed: first.Failed}
	if second != want {
		t.Errorf("the second came to %+v, want %+v", second, want)
	}
	if view := openByName(t, fake, "p-billing", "vOpenOrders"); view.Source == nil || !strings.Contains(view.Source.Definition.Text, "CREATE VIEW") {
		t.Errorf("the source of the view is not held: %+v", view.Source)
	}
}

func TestLoadDetailsOfTheDemoCanBeStopped(t *testing.T) {
	fake := New()
	fake.Delay = time.Hour // the first read never ends by itself
	ctx := context.Background()
	finished := make(chan api.DetailsLoaded)
	go func() {
		loaded, _ := fake.LoadDetails(ctx, "p-billing", "p-billing/billing")
		finished <- loaded
	}()
	for deadline := time.Now().Add(5 * time.Second); billingLoad(fake) == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the database does not say that its details are being read")
		}
	}

	if err := fake.StopLoadingDetails(ctx, "p-billing", "p-billing/billing"); err != nil {
		t.Fatal(err)
	}

	if loaded := <-finished; !loaded.Stopped || loaded.Reason != "" {
		t.Errorf("came to %+v", loaded)
	}
	if progress := billingLoad(fake); progress != nil {
		t.Errorf("it still says %+v", progress)
	}
}

// billingLoad is the progress the demo's Billing database shows.
func billingLoad(fake *Fake) *api.DetailsProgress {
	for _, conn := range fake.Connections(context.Background()) {
		for _, db := range conn.Databases {
			if db.ID == m.DatabaseID("p-billing/billing") {
				return db.DetailsLoad
			}
		}
	}
	return nil
}
