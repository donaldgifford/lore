package workflows

import (
	"reflect"
	"testing"
	"time"
)

var t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// newBudget is a budget whose two resources have limit 5000 and the
// given amounts left, in a window that resets in half an hour.
func newBudget(core, graphql int) *budget {
	b := &budget{in: InstallationWorkflowInput{InstallationID: 1}}
	b.init()
	b.observe(&Readings{
		ObservedAt: t0,
		Resources: map[string]Reading{
			ResourceCore:    {Limit: 5000, Remaining: core, Reset: t0.Add(30 * time.Minute)},
			ResourceGraphQL: {Limit: 5000, Remaining: graphql, Reset: t0.Add(30 * time.Minute)},
		},
	})
	return b
}

func ask(class Class, cost Cost) *AcquireRequest {
	return &AcquireRequest{Holder: "w", Class: class, Cost: cost}
}

// TestAcquireOrdersClasses: as the budget runs down, backfill is turned
// away first, then repair, and a live sync last.
func TestAcquireOrdersClasses(t *testing.T) {
	cost := Cost{Core: 10, GraphQL: 10}
	tests := []struct {
		name    string
		graphql int
		want    map[Class]bool
	}{
		{name: "full", graphql: 5000, want: map[Class]bool{ClassLive: true, ClassRepair: true, ClassBackfill: true}},
		{name: "just above half", graphql: 2510, want: map[Class]bool{ClassLive: true, ClassRepair: true, ClassBackfill: true}},
		{name: "below half", graphql: 2509, want: map[Class]bool{ClassLive: true, ClassRepair: true, ClassBackfill: false}},
		{name: "below a quarter", graphql: 1259, want: map[Class]bool{ClassLive: true, ClassRepair: false, ClassBackfill: false}},
		{name: "just above the live floor", graphql: 110, want: map[Class]bool{ClassLive: true, ClassRepair: false, ClassBackfill: false}},
		{name: "below the live floor", graphql: 109, want: map[Class]bool{ClassLive: false, ClassRepair: false, ClassBackfill: false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, class := range []Class{ClassLive, ClassRepair, ClassBackfill} {
				b := newBudget(5000, tt.graphql)
				res := b.acquire(t0, ask(class, cost))
				if res.Granted != tt.want[class] {
					t.Errorf("acquire(%s) with %d left: granted = %v, want %v", class, tt.graphql, res.Granted, tt.want[class])
				}
				if !res.Granted && res.RetryAt.Before(t0.Add(30*time.Minute)) {
					t.Errorf("acquire(%s) refused until %v, want no sooner than the reset", class, res.RetryAt)
				}
			}
		})
	}
}

func TestAcquireCountsOpenLeases(t *testing.T) {
	b := newBudget(5000, 2600)
	big := Cost{GraphQL: 60}
	if res := b.acquire(t0, ask(ClassBackfill, big)); !res.Granted {
		t.Fatalf("first acquire refused: %+v", res)
	}
	// 2600 left, 60 promised to the open lease, 60 asked: 2480 is under
	// the backfill floor of 2500, though GitHub still says 2600.
	if res := b.acquire(t0, ask(ClassBackfill, big)); res.Granted {
		t.Error("second acquire granted, want it refused for what the open lease may still spend")
	}
	if res := b.acquire(t0, ask(ClassLive, big)); !res.Granted {
		t.Errorf("live acquire refused: %+v", res)
	}
}

func TestAcquireCapsEachClass(t *testing.T) {
	b := newBudget(5000, 5000)
	for i := range policies[ClassBackfill].maxOpen {
		if res := b.acquire(t0, ask(ClassBackfill, Cost{})); !res.Granted {
			t.Fatalf("backfill acquire %d refused: %+v", i, res)
		}
	}
	res := b.acquire(t0, ask(ClassBackfill, Cost{}))
	if res.Granted {
		t.Fatal("backfill acquire over the cap granted")
	}
	if wait := res.RetryAt.Sub(t0); wait < policies[ClassBackfill].wait || wait > time.Minute {
		t.Errorf("backfill acquire over the cap told to wait %v, want about %v", wait, policies[ClassBackfill].wait)
	}
	if res := b.acquire(t0, ask(ClassLive, Cost{})); !res.Granted {
		t.Errorf("live acquire refused while backfill is at its cap: %+v", res)
	}

	// A lease that was never reported is released when it expires.
	later := t0.Add(policies[ClassBackfill].ttl)
	if res := b.acquire(later, ask(ClassBackfill, Cost{})); !res.Granted {
		t.Errorf("backfill acquire after the leases expired refused: %+v", res)
	}
}

func TestAcquireBeforeTheLimitIsKnown(t *testing.T) {
	b := &budget{in: InstallationWorkflowInput{InstallationID: 1}}
	b.init()
	if res := b.acquire(t0, ask(ClassLive, costSync)); !res.Granted {
		t.Errorf("live acquire refused before the limit is known: %+v", res)
	}
	for _, class := range []Class{ClassRepair, ClassBackfill} {
		res := b.acquire(t0, ask(class, costSync))
		if res.Granted || !res.RetryAt.Equal(t0.Add(unknownWait)) {
			t.Errorf("acquire(%s) before the limit is known = %+v, want a short wait", class, res)
		}
	}
}

func TestAcquireAfterTheWindowRolledOver(t *testing.T) {
	b := newBudget(0, 0)
	if res := b.acquire(t0, ask(ClassBackfill, costBackfillPage)); res.Granted {
		t.Fatal("acquire granted with nothing left")
	}
	if res := b.acquire(t0.Add(31*time.Minute), ask(ClassBackfill, costBackfillPage)); !res.Granted {
		t.Errorf("acquire after the reset refused: %+v", res)
	}
}

func TestReport(t *testing.T) {
	b := newBudget(5000, 5000)
	res := b.acquire(t0, ask(ClassLive, costSync))
	pause := t0.Add(2 * time.Minute)
	b.report(&Report{
		LeaseID: res.LeaseID,
		RetryAt: pause,
		After: &Readings{
			ObservedAt: t0.Add(time.Second),
			Resources:  map[string]Reading{ResourceGraphQL: {Remaining: 4990, Reset: t0.Add(30 * time.Minute)}},
		},
	})

	if n := len(b.in.State.Leases); n != 0 {
		t.Errorf("open leases after report = %d, want 0", n)
	}
	g := b.in.State.Resources[ResourceGraphQL]
	if g.Remaining != 4990 || g.Limit != 5000 {
		t.Errorf("graphql after report = %+v, want 4990 left of the 5000 already known", g)
	}
	if c := b.in.State.Resources[ResourceCore]; c.Remaining != 5000 {
		t.Errorf("core after a report that did not mention it = %+v, want it untouched", c)
	}

	// GitHub asked for a pause: nobody gets in before it ends.
	for _, class := range []Class{ClassLive, ClassRepair, ClassBackfill} {
		if got := b.acquire(t0.Add(time.Minute), ask(class, Cost{})); got.Granted || got.RetryAt.Before(pause) {
			t.Errorf("acquire(%s) during the pause = %+v, want refused until %v", class, got, pause)
		}
	}
	if got := b.acquire(pause, ask(ClassLive, Cost{})); !got.Granted {
		t.Errorf("acquire after the pause refused: %+v", got)
	}

	// An older reading that arrives late changes nothing.
	b.observe(&Readings{ObservedAt: t0, Resources: map[string]Reading{ResourceGraphQL: {Remaining: 1}}})
	if g := b.in.State.Resources[ResourceGraphQL]; g.Remaining != 4990 {
		t.Errorf("graphql after a stale reading = %+v, want 4990 left", g)
	}
}

func TestValidateAcquire(t *testing.T) {
	tests := []struct {
		name    string
		req     *AcquireRequest
		wantErr bool
	}{
		{name: "live", req: ask(ClassLive, costSync)},
		{name: "nil", req: nil, wantErr: true},
		{name: "no holder", req: &AcquireRequest{Class: ClassLive}, wantErr: true},
		{name: "unknown class", req: ask(Class(2), costSync), wantErr: true},
		{name: "negative cost", req: ask(ClassLive, Cost{Core: -1}), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateAcquire(nil, tt.req); (err != nil) != tt.wantErr {
				t.Errorf("validateAcquire() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	tests := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0}, {1, 30 * time.Second}, {2, time.Minute}, {3, 2 * time.Minute}, {6, 10 * time.Minute}, {60, 10 * time.Minute},
	}
	for _, tt := range tests {
		if got := backoff(tt.failures); got != tt.want {
			t.Errorf("backoff(%d) = %v, want %v", tt.failures, got, tt.want)
		}
	}
}

func TestMergeHints(t *testing.T) {
	repair := &Hint{Class: ClassRepair, Deep: true, At: t0.Add(time.Minute)}
	live := &Hint{Class: ClassLive, At: t0}

	got := mergeHints(mergeHints(nil, repair), live)
	if want := (Hint{Class: ClassLive, Deep: true, At: t0}); !reflect.DeepEqual(*got, want) {
		t.Errorf("mergeHints(repair, live) = %+v, want %+v", *got, want)
	}
	traced := mergeHints(mergeHints(mergeHints(nil, &Hint{Traceparent: "a"}), &Hint{}), &Hint{Traceparent: "b"})
	if got := traced.links(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("links of merged hints = %v, want [a b]: the first trace, then the others", got)
	}
	if got := mergeHints(nil, &Hint{}); got.Class != ClassLive {
		t.Errorf("mergeHints(nil, a hint with no class) = %+v, want it live", *got)
	}
	if got := mergeHints(mergeHints(nil, &Hint{Issue: true}), &Hint{}); !got.Issue {
		t.Error("mergeHints(an issue's hint, one that does not say) is not an issue: any hint that knows decides")
	}
}
