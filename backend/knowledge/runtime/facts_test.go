package runtime_test

import (
	"errors"
	"fmt"
	"testing"

	"knowledge/runtime"
	"knowledge/semantic"
)

// TestFactsCountWhatWasAskedAndWhatTookEffect: the facts of a window count
// the operations asked for by what came of them, the changes that actually
// took effect, and people's corrections, each apart; of a run, or of all; and
// of the versions named, the latest resolved, never past them.
func TestFactsCountWhatWasAskedAndWhatTookEffect(t *testing.T) {
	rt := layered(t)
	base := current(t, rt)
	n := 0
	ask := func(run string, caller semantic.Caller, from runtime.Version, ops ...semantic.Op) error {
		n++
		_, err := rt.Submit(ctx, caller, runtime.ChangeRequest{Run: run, Key: fmt.Sprintf("F%d", n), Base: from, Reason: "x", Ops: ops})
		return err
	}
	must(t, ask("r1", agents, base, semantic.MergeNodes{Into: "N1", Nodes: []string{"N2"}}))
	if err := ask("r1", agents, current(t, rt), semantic.MergeNodes{Into: "N3", Nodes: []string{"N2"}}); !errors.Is(err, semantic.ErrState) {
		t.Fatalf("merging a merged node: %v", err)
	}
	must(t, ask("r1", agents, current(t, rt), semantic.VerifyNode{Node: "N3", Verification: semantic.Verified}))
	if err := ask("r1", agents, base, semantic.VerifyNode{Node: "N3", Verification: semantic.Refuted}); !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("on a stale base: %v", err)
	}
	must(t, ask("r1", agents, current(t, rt), semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified}))
	beforeCorrection := current(t, rt)
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "refuted by the data",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Refuted})
	must(t, err)

	run, err := rt.Facts(ctx, runtime.FactFilter{Run: "r1", From: base, To: runtime.Latest})
	must(t, err)
	if run.To != current(t, rt) {
		t.Errorf("the window up to the latest ends at %d, want %d", run.To, current(t, rt))
	}
	asked := map[string]runtime.RequestFacts{}
	for _, f := range run.Requests {
		asked[string(f.Kind)+" "+f.Verb] = f
	}
	if m := asked["organization merge nodes"]; m.Committed != 1 || m.Rejected != 1 || m.Conflicted != 0 {
		t.Errorf("merges asked for %+v", m)
	}
	if v := asked["organization verify node"]; v.Rejected != 1 || v.Conflicted != 1 || v.NoOp != 1 || v.Committed != 1 {
		t.Errorf("verifications asked for %+v", v)
	}
	if len(run.Corrections) != 0 || asked["correction verify node"] != (runtime.RequestFacts{}) {
		t.Errorf("a run's facts with people's corrections in: %+v", run)
	}
	merged := 0
	for _, c := range run.Changes {
		if c.Type == runtime.Merged {
			merged += c.Count
			if c.By != runtime.Organization || c.Kind != semantic.KindNode || c.Domain != "D-pay" {
				t.Errorf("merges took effect %+v", c)
			}
		}
	}
	if merged != 1 {
		t.Errorf("%d merges took effect, want 1: %+v", merged, run.Changes)
	}

	later, err := rt.Facts(ctx, runtime.FactFilter{Run: "r1", From: base + 1, To: runtime.Latest})
	must(t, err)
	for _, f := range later.Requests {
		if f.Verb == "merge nodes" && f.Committed != 0 {
			t.Errorf("the merge that made version %d, in the window after it: %+v", base+1, f)
		}
	}

	all, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: runtime.Latest})
	must(t, err)
	if len(all.Corrections) != 1 || all.Corrections[0] != (runtime.CorrectionFacts{Type: runtime.CorrectsVerification, Status: runtime.CorrectionEffective, Count: 1}) {
		t.Errorf("corrections %+v", all.Corrections)
	}
	before, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: beforeCorrection})
	must(t, err)
	if len(before.Corrections) != 0 {
		t.Errorf("corrections before the correction %+v", before.Corrections)
	}
	for _, f := range before.Requests {
		if f.Kind == runtime.Correction {
			t.Errorf("a correction asked for before it was made %+v", f)
		}
	}
	if _, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: current(t, rt) + 1}); !errors.Is(err, semantic.ErrInvalid) {
		t.Errorf("a window past the latest version: %v", err)
	}
}

// TestFactsCountEveryPersonsChange: a person's request made without the
// contract of corrections is counted among the corrections, of no type, and
// one that changed nothing at the version it was taken at.
func TestFactsCountEveryPersonsChange(t *testing.T) {
	rt := layered(t)
	base := current(t, rt)
	apply(t, rt, person, semantic.VerifyNode{Node: "N2", Verification: semantic.Verified})
	_, err := correct(t, rt, runtime.Corrected{Type: runtime.CorrectsVerification, Target: runtime.Ref{Kind: semantic.KindNode, ID: "N1"}}, "already unverified",
		semantic.VerifyNode{Node: "N1", Verification: semantic.Unverified})
	must(t, err)
	facts, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: runtime.Latest})
	must(t, err)
	want := []runtime.CorrectionFacts{
		{Type: "", Status: runtime.CorrectionEffective, Count: 1},
		{Type: runtime.CorrectsVerification, Status: runtime.CorrectionUnchanged, Count: 1},
	}
	if fmt.Sprint(facts.Corrections) != fmt.Sprint(want) {
		t.Errorf("corrections %+v, want %+v", facts.Corrections, want)
	}
}

// TestFactsOfAWindowAreTheSameNamedEitherWay: a window up to the current
// version, named as the latest or by its number, has the same facts, the
// requests made while it is current among them, and is open; once a later
// version is committed, the window up to it is closed, and those requests
// are of the window from it.
func TestFactsOfAWindowAreTheSameNamedEitherWay(t *testing.T) {
	rt := layered(t)
	base := current(t, rt)
	must(t, try(t, rt, agents, semantic.VerifyNode{Node: "N3", Verification: semantic.Verified}))
	if err := try(t, rt, agents, semantic.MergeNodes{Into: "N3", Nodes: []string{"N3"}}); err == nil {
		t.Fatal("merging a node into itself")
	}
	to := current(t, rt)
	latest, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: runtime.Latest})
	must(t, err)
	named, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: to})
	must(t, err)
	if fmt.Sprint(latest) != fmt.Sprint(named) || !named.Open {
		t.Errorf("up to the latest %+v, up to %d %+v: want the same, open", latest, to, named)
	}
	rejected := func(f runtime.Facts) (n int) {
		for _, r := range f.Requests {
			n += r.Rejected
		}
		return n
	}
	if rejected(named) != 1 {
		t.Errorf("facts %+v: want the merge rejected while %d is current", named, to)
	}

	must(t, try(t, rt, agents, semantic.VerifyNode{Node: "N1", Verification: semantic.Verified}))
	closed, err := rt.Facts(ctx, runtime.FactFilter{From: base, To: to})
	must(t, err)
	next, err := rt.Facts(ctx, runtime.FactFilter{From: to, To: runtime.Latest})
	must(t, err)
	if closed.Open || rejected(closed) != 0 || rejected(next) != 1 {
		t.Errorf("up to %d %+v, from it %+v: want it closed, the rejected merge of the window from it", to, closed, next)
	}
}
