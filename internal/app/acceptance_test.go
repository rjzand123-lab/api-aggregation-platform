package app

import (
	b "aiapigo/internal/app/billingv2"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

// Run only in a disposable empty database created by the acceptance harness.
func TestLedgerAcceptance(t *testing.T) {
	if os.Getenv("MYSQL_DB") != "ledger_acceptance_test" {
		t.Skip("isolated SQL ledger")
	}
	a := newDeliverTestApp(t)
	row, e := a.DB.QueryRow("SELECT COUNT(*) n FROM information_schema.tables WHERE table_schema=DATABASE()")
	if e != nil || intOf(row, "n") != 0 {
		t.Fatal("expected empty database")
	}
	for _, ddl := range schemaBillingV2LedgerTables {
		if _, _, e = a.DB.Exec(ddl); e != nil {
			t.Fatal(e)
		}
	}
	store := b.NewStore(a.DB)
	account, e := store.EnsureAccount(b.OwnerUser, 77)
	if e != nil {
		t.Fatal(e)
	}
	expected := int64(1000000)
	input := b.AdjustInput{AccountID: account.ID, AmountU: expected, EntryType: b.EntryRecharge, IdempotencyKey: "acceptance/seed", Operator: "test"}
	for i := range 2 {
		_, created, e := store.Adjust(input)
		if e != nil || created != (i == 0) {
			t.Fatal("seed", i, e)
		}
	}
	rng := rand.New(rand.NewPCG(42, 13))
	for i := range 24 {
		id := fmt.Sprintf("acceptance-%d", i)
		amount := 1 + rng.Int64N(500)
		for j := range 2 {
			r, e := store.PreHold(id, account.ID, 500)
			if e != nil || r.Created != (j == 0) {
				t.Fatal("hold", id, j, e)
			}
		}
		if i%4 == 0 {
			for j := range 2 {
				r, e := store.Release(id, "cancel")
				if e != nil || r.Created != (j == 0) {
					t.Fatal("release", id, j, e)
				}
			}
		} else {
			r, e := store.Settle(id, amount, b.SettleDetail{})
			if e != nil || !r.Created {
				t.Fatal("settle", e)
			}
			expected -= amount
			if replay, e := store.Settle(id, amount, b.SettleDetail{}); e != nil || replay.Created {
				t.Fatal("replay", e)
			}
			if i%3 == 0 {
				for j := range 2 {
					rev, e := store.Reverse(r.Settle.ID, "acceptance", "test")
					if e != nil || rev.Created != (j == 0) {
						t.Fatal("reverse", id, j, e)
					}
				}
				expected += amount
			}
		}
		acc, e := store.GetAccount(account.ID)
		if e != nil || acc.AvailableU != expected || acc.FrozenU != 0 {
			t.Fatal(id, acc, e, expected)
		}
	}
	if _, e = store.PreHold("concurrent", account.ID, 250); e != nil {
		t.Fatal(e)
	}
	if rows, e := store.CheckAccountBalances(); e != nil || len(rows) != 0 {
		t.Fatal("active hold", rows, e)
	}
	other, e := store.PreHold("reverse-active", account.ID, 100)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.Reverse(other.Entry.ID, "cancel", "test"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Settle("reverse-active", 100, b.SettleDetail{}); !errors.Is(e, b.ErrConflict) {
		t.Fatal("settled reversed hold", e)
	}
	released, e := store.PreHold("released", account.ID, 100)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.Release("released", "cancel"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Reverse(released.Entry.ID, "cancel", "test"); !errors.Is(e, b.ErrConflict) {
		t.Fatal("reused other frozen funds", e)
	}
	var wg sync.WaitGroup
	var n atomic.Int64
	for range 8 {
		wg.Go(func() {
			r, e := store.Settle("concurrent", 200, b.SettleDetail{})
			if e != nil {
				t.Error(e)
			} else if r.Created {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("settled %d times", n.Load())
	}
	if acc, e := store.GetAccount(account.ID); e != nil || acc.AvailableU != expected-200 || acc.FrozenU != 0 {
		t.Fatal("final balance", acc, e)
	}
	rows, e := store.CheckAccountBalances()
	if e != nil || len(rows) != 0 {
		t.Fatal("mismatch", rows, e)
	}
	t.Logf("zero ledger mismatches after 24 sequences and 8 concurrent settlements, balance=%d", expected-200)
}
