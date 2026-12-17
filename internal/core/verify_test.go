package core

import (
	"strings"
	"testing"

	"troth/internal/api"
	"troth/internal/core/fake"
	m "troth/internal/model"
)

// C11 (API level): Verify agrees on a clean fixture and catches a planted error.
func TestC11_VerifyAgreesAndCatchesPlantedError(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, key)
	verifyView, err := f.core.Verify(f.ctx, f.profileID, f.billingID)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range verifyView.Checks {
		if check.Outcome != outAgrees {
			t.Fatalf("%s: %s %v", check.ID, check.Outcome, check.Findings)
		}
	}
	if findings := strings.Join(verifyView.Checks[3].Findings, " "); strings.Contains(findings, "Not checked") {
		t.Fatalf("V4 checks tables that were not opened too: %v", findings)
	}
	f.catalog.PlantSecondSource(func(columns []m.NamedColumn) []m.NamedColumn {
		var out []m.NamedColumn
		for _, column := range columns {
			if column.Object == "OrderLines" || (column.Object == "Orders" && column.Column == "Total") {
				continue
			}
			out = append(out, column)
		}
		return out
	})
	verifyView, _ = f.core.Verify(f.ctx, f.profileID, f.billingID)
	if verifyView.Checks[0].Outcome != outDiffers || verifyView.Checks[3].Outcome != outDiffers {
		t.Fatalf("V1 and V4 must find the planted error: %+v", verifyView.Checks)
	}
	if findings := strings.Join(verifyView.Checks[3].Findings, " "); !strings.Contains(findings, "dbo.OrderLines") {
		t.Fatalf("V4 must name the table nobody opened: %v", findings)
	}
	if mark := f.databaseView(f.profileID, f.billingID).Names.Mark; mark.Kind != api.MarkInconsistent {
		t.Fatalf("a Verify difference marks the names inconsistent: %+v", mark)
	}
	if mark := f.heldObject(f.profileID, key).Unit.Mark; mark.Kind != api.MarkInconsistent {
		t.Fatalf("a Verify difference marks the object inconsistent: %+v", mark)
	}
	f.catalog.PlantSecondSource(nil)
	if mark := f.loadNames(f.profileID, f.billingID).Database.Names.Mark; mark.Kind != api.MarkRead {
		t.Fatalf("a new read clears the Verify mark: %+v", mark)
	}
	// V3 and V5: a held name the server resolves elsewhere.
	f.catalog.Rename(f.customers, "Clients")
	verifyView, _ = f.core.Verify(f.ctx, f.profileID, f.billingID)
	if verifyView.Checks[2].Outcome != outDiffers || verifyView.Checks[4].Outcome != outDiffers {
		t.Fatalf("V3 and V5 must find the rename: %+v", verifyView.Checks)
	}
	// V6: evidence against what is remembered.
	f.billing.Recreate("another", "2026-12-16T09:00:00.000")
	verifyView, _ = f.core.Verify(f.ctx, f.profileID, f.billingID)
	if verifyView.Checks[5].Outcome != outDiffers {
		t.Fatalf("V6 must report another database: %+v", verifyView.Checks[5])
	}
}

// Review 18: Verify's findings apply only to the unit generation it checked.
func TestVerifyFindingsOnlyForCheckedGeneration(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.PlantSecondSource(func(columns []m.NamedColumn) []m.NamedColumn {
		var out []m.NamedColumn
		for _, column := range columns {
			if column.Object != "OrderLines" {
				out = append(out, column)
			}
		}
		return out
	})
	comparing := f.catalog.Pause("second:after-header@Billing")
	verified := inBackground(func() api.VerifyView { view, _ := f.core.Verify(f.ctx, f.profileID, f.billingID); return view })
	waitReached(t, comparing)
	f.loadNames(f.profileID, f.billingID) // a new generation of the names unit
	comparing.Release()

	view := receive(t, verified)
	if view.Checks[0].Outcome != outDiffers {
		t.Fatalf("setup: V1 finds the planted difference: %+v", view.Checks[0])
	}
	if mark := f.databaseView(f.profileID, f.billingID).Names.Mark; mark.Kind == api.MarkInconsistent {
		t.Fatalf("findings about an older read marked a newer one: %+v", mark)
	}
}

// Review 19: A second source whose passes differ is not used.
func TestVerifyRejectsChangingSecondSource(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	count := 0
	remove := f.catalog.Hook("second:between-passes", func() {
		count++
		f.billing.AddTable("dbo", "Churn"+string(rune('A'+count)), fake.Col{Name: "Id", Type: "int"})
	})
	defer remove()

	view, err := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if err != nil {
		t.Fatal(err)
	}
	if view.Checks[0].Outcome != outNot || !strings.Contains(strings.Join(view.Checks[0].Findings, " "), "passes differ") {
		t.Fatalf("V1 must not use a changing second source: %+v", view.Checks[0])
	}
}

// Review 20: V5 also compares loaded source.
func TestVerifyComparesLoadedSource(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	view := f.billing.AddObject(m.ClassView, "dbo", "OpenOrders", fake.Col{Name: "Id", Type: "int"})
	f.loadNames(f.profileID, f.billingID)
	key := f.keyOf(f.profileID, f.billingID, "dbo", "OpenOrders")
	f.core.Source(f.ctx, f.profileID, key)
	f.catalog.SetDefinition(view, m.Definition{State: m.DefPresent, Text: "CREATE VIEW OpenOrders AS SELECT 2"})

	verifyView, _ := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if verifyView.Checks[4].Outcome != outDiffers || !strings.Contains(strings.Join(verifyView.Checks[4].Findings, " "), "source differs") {
		t.Fatalf("V5 must compare loaded source: %+v", verifyView.Checks[4])
	}
	if mark := heldSource(t, f.core, f.profileID, key).Unit.Mark; mark.Kind != api.MarkInconsistent {
		t.Fatalf("the source unit is marked inconsistent: %+v", mark)
	}
}

// Review 21: Verify compares the new session's certificate with the remembered one.
func TestVerifyChecksCertificate(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.catalog.SetCert("c0ffee-replaced")

	view, _ := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if view.Checks[5].Outcome != outDiffers || !strings.Contains(strings.Join(view.Checks[5].Findings, " "), "certificate") {
		t.Fatalf("V6 must compare the certificate: %+v", view.Checks[5])
	}
	for _, check := range view.Checks[:5] {
		if check.Outcome != outNot {
			t.Fatalf("nothing read in an untrusted session is compared: %+v", check)
		}
	}
}

// Review 33: A check that ran out of its limit is not a difference.
func TestNotCheckedIsNotDiffers(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.core.limits.VerifyResolveMax = 1

	view, _ := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if view.Checks[2].Outcome != outAgrees || !strings.Contains(strings.Join(view.Checks[2].Findings, " "), "Not checked:") {
		t.Fatalf("V3 agrees on what it checked and lists what it did not: %+v", view.Checks[2])
	}
}

// Review 34: V4 compares types, and V2 lets the server decide which names are equal.
func TestV4ComparesTypesAndV2AsksTheServer(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	f.openObject(f.profileID, f.keyOf(f.profileID, f.billingID, "dbo", "Orders"))
	f.catalog.PlantSecondSource(func(columns []m.NamedColumn) []m.NamedColumn {
		for i := range columns {
			if columns[i].Object == "Orders" && columns[i].Column == "Total" {
				columns[i].Type = "money"
			}
		}
		return columns
	})

	view, _ := f.core.Verify(f.ctx, f.profileID, f.billingID)
	if view.Checks[3].Outcome != outDiffers {
		t.Fatalf("V4 must find a type-only difference: %+v", view.Checks[3])
	}

	f.catalog.PlantSecondSource(nil)
	f.billing.AddTable("dbo", "orders", fake.Col{Name: "Id", Type: "int"}) // equal to Orders under a case-insensitive collation
	f.loadNames(f.profileID, f.billingID)
	view, _ = f.core.Verify(f.ctx, f.profileID, f.billingID)
	if view.Checks[1].Outcome != outDiffers || !strings.Contains(strings.Join(view.Checks[1].Findings, " "), "same name to the server") {
		t.Fatalf("V2 must use the server's equality: %+v", view.Checks[1])
	}
}

// Verify V5 compares properties and not-shown features too.
func TestVerifyComparesPropertiesAndNotShown(t *testing.T) {
	f := newFixture(t, m.EnvDev)
	f.loadNames(f.profileID, f.billingID)
	orders := f.keyOf(f.profileID, f.billingID, "dbo", "Orders")
	f.openObject(f.profileID, orders)

	f.catalog.SetNotShown(f.orders, "Column ValidFrom is GENERATED ALWAYS AS ROW START.")
	view, _ := f.core.Verify(f.ctx, f.profileID, f.billingID)

	if view.Checks[4].Outcome != outDiffers {
		t.Fatalf("V5 must see a new not-shown feature: %+v", view.Checks[4])
	}
}
