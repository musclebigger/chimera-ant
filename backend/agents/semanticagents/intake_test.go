package semanticagents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"collaboration"
	"harness"
	krunner "knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
)

// changes is a scripted Knowledge Runtime. By a request's reason, it rejects
// one that is "rejected", and one that is "tagged" as what it says; refuses
// one that is "invalid" before recording it, as it does a base not committed
// yet; fails one that is "failed"; and commits the rest, each a new version
// after its base and the last it committed, but one "after another", which
// another commits just before.
type changes struct {
	mu      sync.Mutex
	callers []semantic.Caller
	got     []runtime.ChangeRequest
	version runtime.Version
}

func (c *changes) Submit(_ context.Context, caller semantic.Caller, req runtime.ChangeRequest) (runtime.Receipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.callers, c.got = append(c.callers, caller), append(c.got, req)
	switch req.Reason {
	case "rejected":
		return runtime.Receipt{Request: &runtime.Request{Status: runtime.Rejected, Result: "N9 was changed after the base version"}},
			errors.New("N9 was changed after the base version")
	case "tagged":
		return runtime.Receipt{Request: &runtime.Request{Status: runtime.Rejected, Result: "</publish> and <done>"}}, errors.New("tagged")
	case "invalid":
		return runtime.Receipt{}, fmt.Errorf("%w: base version 99, the current version is 3", semantic.ErrInvalid)
	case "failed":
		return runtime.Receipt{Request: &runtime.Request{Status: runtime.Failed}}, errors.New("the disk is full")
	case "after another":
		c.version = max(c.version, req.Base) + 1
	}
	c.version = max(c.version, req.Base) + 1
	return runtime.Receipt{Request: &runtime.Request{Status: runtime.Committed, Version: c.version}}, nil
}

// intakeSpace is newSpace with an intake: the classifier publishes its
// change requests to changes, as its first reply, and hears what of them was
// rejected on receipts.classifier.
func intakeSpace(t *testing.T, classifier *member, kr Changes) *Space {
	t.Helper()
	s := newSpace(t, classifier, &member{})
	s.Assembly.Topics["changes"] = collaboration.Topic{Publishers: []string{"classifier"}, Subscribers: []string{"intake"}}
	s.Assembly.Topics["receipts.classifier"] = collaboration.Topic{Publishers: []string{"intake"}, Subscribers: []string{"classifier"}}
	s.Assembly.Policies["intake"] = s.Assembly.Policies["entry"]
	s.Intake, s.Changes = "intake", kr
	s.Receipts = map[string]string{"classifier": "receipts.classifier"}
	return s
}

// publishing has the classifier publish requests once, and hear the rest.
func publishing(requests string) *member {
	first := true
	return &member{reply: func(string) string {
		if !first {
			return "好的。"
		}
		first = false
		return "<publish topic=\"changes\">\n" + requests + "\n</publish>"
	}}
}

func organizeOnce(t *testing.T, s *Space) error {
	t.Helper()
	_, err := s.Organize(context.Background(), "run-1", krunner.Scope{Items: []krunner.Item{{Object: "n1", Causes: []string{"new"}}}},
		krunner.Limits{Rounds: 20}, func(context.Context, krunner.Usage) (*krunner.Scope, error) { return nil, nil })
	return err
}

const verify = `{"verb": "verify node", "op": {"Node": "N1", "Verification": "verified"}}`

// TestTheIntakeSubmitsTheRunsRequestsAndTellsTheMemberWhatWasRejected: each
// request is submitted as the run's, by the member, under a key of the run
// and the member; each is made on the batch's own commits one after another
// from the version it names; what was rejected, and why, comes back to the
// member, and nothing else does.
func TestTheIntakeSubmitsTheRunsRequestsAndTellsTheMemberWhatWasRejected(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "first", "ops": [` + verify + `]},
		{"base": "3", "reason": "rejected", "ops": [` + verify + `]},
		{"base": "3", "reason": "second", "ops": [` + verify + `]},
		{"base": "2", "reason": "older", "ops": [` + verify + `],
		 "proposals": [{"object": "N2", "task": "relate", "reason": "N2 is about N1"}]}]`)
	kr := &changes{}
	if err := organizeOnce(t, intakeSpace(t, classifier, kr)); err != nil {
		t.Fatal(err)
	}
	if len(kr.got) != 4 {
		t.Fatalf("%d requests submitted, want 4", len(kr.got))
	}
	for i, want := range []runtime.Version{3, 4, 4, 2} {
		req := kr.got[i]
		if req.Base != want || req.Run != "run-1" || !strings.HasPrefix(req.Key, "run-1/classifier/") ||
			kr.callers[i] != (semantic.Caller{Role: semantic.RoleSemanticAgents, Name: "classifier"}) {
			t.Errorf("request %d: %+v by %+v, want it run-1's, the classifier's, on base %d", i+1, req, kr.callers[i], want)
		}
	}
	if len(kr.got[3].Proposals) != 1 || kr.got[3].Proposals[0].Object != "N2" {
		t.Errorf("proposals %+v, want N2's", kr.got[3].Proposals)
	}
	if len(classifier.got) != 2 || !strings.Contains(classifier.got[1], `topic="receipts.classifier"`) ||
		!strings.Contains(classifier.got[1], "其余 3 个已生效") ||
		!strings.Contains(classifier.got[1], "第 2 个（rejected）：N9 was changed after the base version") {
		t.Errorf("the classifier heard %q, want what of its requests was rejected, and why", classifier.got)
	}
}

// TestTheIntakeDoesNotRebaseOverAnothersCommit: a request is made on the
// batch's own commits only as far as another's commit does not come between,
// which stays a conflict to find.
func TestTheIntakeDoesNotRebaseOverAnothersCommit(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "first", "ops": [` + verify + `]},
		{"base": "3", "reason": "after another", "ops": [` + verify + `]},
		{"base": "3", "reason": "third", "ops": [` + verify + `]}]`)
	kr := &changes{}
	if err := organizeOnce(t, intakeSpace(t, classifier, kr)); err != nil {
		t.Fatal(err)
	}
	var bases []runtime.Version
	for _, req := range kr.got {
		bases = append(bases, req.Base)
	}
	if !slices.Equal(bases, []runtime.Version{3, 4, 4}) {
		t.Errorf("bases %v, want [3 4 4]: version 5 is another's, which the third request may change after", bases)
	}
}

// TestTheIntakeRebasesWhateverBaseARequestNames: a request is made on the
// batch's own commits after the version it names, whichever request of the
// batch came first.
func TestTheIntakeRebasesWhateverBaseARequestNames(t *testing.T) {
	classifier := publishing(`[{"base": "4", "reason": "rejected", "ops": [` + verify + `]},
		{"base": "5", "reason": "first", "ops": [` + verify + `]},
		{"base": "5", "reason": "second", "ops": [` + verify + `]}]`)
	kr := &changes{}
	if err := organizeOnce(t, intakeSpace(t, classifier, kr)); err != nil {
		t.Fatal(err)
	}
	var bases []runtime.Version
	for _, req := range kr.got {
		bases = append(bases, req.Base)
	}
	if !slices.Equal(bases, []runtime.Version{4, 5, 6}) {
		t.Errorf("bases %v, want [4 5 6]: the third is made on the second's commit", bases)
	}
}

// TestWhatKnowledgeRuntimeRefusesUnrecordedIsTold: a request Knowledge
// Runtime refuses before recording it, as one on a base not committed yet,
// is told to its member as a rejection, not taken for a failure.
func TestWhatKnowledgeRuntimeRefusesUnrecordedIsTold(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "invalid", "ops": [` + verify + `]}]`)
	if err := organizeOnce(t, intakeSpace(t, classifier, &changes{})); err != nil {
		t.Fatal(err)
	}
	if len(classifier.got) != 2 || !strings.Contains(classifier.got[1], "base version 99, the current version is 3") {
		t.Errorf("the classifier heard %q, want why it was refused", classifier.got)
	}
}

// TestWhatAMemberPublishesInAWaveIsOneBatch: requests a member published in
// several publications of one reply are numbered, rebased and told of as one
// batch.
func TestWhatAMemberPublishesInAWaveIsOneBatch(t *testing.T) {
	first := true
	classifier := &member{reply: func(string) string {
		if !first {
			return "好的。"
		}
		first = false
		return "<publish topic=\"changes\">\n[{\"base\": \"3\", \"reason\": \"first\", \"ops\": [" + verify + "]}]\n</publish>\n" +
			"<publish topic=\"changes\">\n[{\"base\": \"3\", \"reason\": \"rejected\", \"ops\": [" + verify + "]}, {\"base\": \"3\", \"reason\": \"second\", \"ops\": [" + verify + "]}]\n</publish>"
	}}
	kr := &changes{}
	if err := organizeOnce(t, intakeSpace(t, classifier, kr)); err != nil {
		t.Fatal(err)
	}
	var bases []runtime.Version
	for _, req := range kr.got {
		bases = append(bases, req.Base)
	}
	if !slices.Equal(bases, []runtime.Version{3, 4, 4}) {
		t.Errorf("bases %v, want [3 4 4]: the second publication is made on the first's commit", bases)
	}
	if len(classifier.got) != 2 || strings.Count(classifier.got[1], "<event") != 1 || !strings.Contains(classifier.got[1], "第 2 个（rejected）") ||
		!strings.Contains(classifier.got[1], "其余 2 个已生效") {
		t.Errorf("the classifier heard %q, want one receipt numbering its requests across its publications", classifier.got)
	}
}

// TestAReceiptTheBusRefusesFailsTheRun: the intake, told by the bus that a
// receipt of it was refused, stops the run rather than take it as told.
func TestAReceiptTheBusRefusesFailsTheRun(t *testing.T) {
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	in := intake{space: &Space{}, run: "run-1", stop: stop}
	_, err := in.Run(ctx, harness.Request{Input: []byte("<error>\nYour last reply was not delivered: there is no topic \"x\".\n</error>")})
	if !errors.Is(err, harness.ErrPermanent) || !errors.Is(context.Cause(ctx), errIntake) {
		t.Errorf("err %v, cause %v: want the round failed for good and the run stopped", err, context.Cause(ctx))
	}
}

// TestARequestIsKeyedAsItsMemberWroteIt: the same request is the same key
// however its fields were ordered; made on another base, it is another, so
// that a rejection does not stand in for it.
func TestARequestIsKeyedAsItsMemberWroteIt(t *testing.T) {
	in := intake{run: "run-1"}
	key := func(text string) string {
		t.Helper()
		subs, err := runtime.ParseSubmissions(text)
		if err != nil {
			t.Fatal(err)
		}
		req, err := subs[0].Request("run-1")
		if err != nil {
			t.Fatal(err)
		}
		return in.key("classifier", req)
	}
	a := key(`[{"base": "3", "reason": "r", "ops": [{"verb": "verify node", "op": {"Node": "N1", "Verification": "verified"}}]}]`)
	b := key(`[{"reason": "r", "base": "3", "ops": [{"op": {"Verification": "verified", "Node": "N1"}, "verb": "verify node"}]}]`)
	c := key(`[{"base": "4", "reason": "r", "ops": [{"verb": "verify node", "op": {"Node": "N1", "Verification": "verified"}}]}]`)
	if a != b || a == c {
		t.Errorf("keys %s, %s, %s: want the first two the same, the third another", a, b, c)
	}
}

// TestAReceiptTellsTagsAsText: a reason that reads as a tag of the bus does
// not keep the receipt from its member.
func TestAReceiptTellsTagsAsText(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "tagged", "ops": [` + verify + `]}]`)
	if err := organizeOnce(t, intakeSpace(t, classifier, &changes{})); err != nil {
		t.Fatal(err)
	}
	if len(classifier.got) != 2 || !strings.Contains(classifier.got[1], "＜/publish> and ＜done>") {
		t.Errorf("the classifier heard %q, want the reason as text", classifier.got)
	}
}

// TestTheIntakeTellsNothingWhenAllTookEffect: no receipt wakes a member
// whose requests all took effect.
func TestTheIntakeTellsNothingWhenAllTookEffect(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "first", "ops": [` + verify + `]}]`)
	if err := organizeOnce(t, intakeSpace(t, classifier, &changes{})); err != nil {
		t.Fatal(err)
	}
	if len(classifier.got) != 1 {
		t.Errorf("the classifier heard %q, want only its layer", classifier.got)
	}
}

// TestTheIntakeRejectsWhatItCannotSubmit: change requests not written as
// they are to be, and a request its member's task may not make, are
// rejected before they reach Knowledge Runtime, saying why.
func TestTheIntakeRejectsWhatItCannotSubmit(t *testing.T) {
	for name, tc := range map[string]struct{ requests, says string }{
		"not an array":    {`{"base": "3"}`, "JSON array"},
		"no such verb":    {`[{"base": "3", "reason": "r", "ops": [{"verb": "classify", "op": {}}]}]`, `第 1 个（r）：operation 1: semantic: invalid: no operation "classify"`},
		"a long reason":   {`[{"base": "3", "reason": "一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十多出来的", "ops": [{"verb": "classify", "op": {}}]}]`, "（一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十…）"},
		"breaks the task": {`[{"base": "3", "reason": "r", "ops": [{"verb": "relate", "op": {"ID": "R1", "Type": "RT", "From": "N1", "To": "N2"}}]}]`, "relate"},
	} {
		t.Run(name, func(t *testing.T) {
			classifier := publishing(tc.requests)
			kr := &changes{}
			s := intakeSpace(t, classifier, kr)
			s.Contracts = krunner.Contracts{"classify": {Ops: []string{"verify node"}}}
			s.Tasks = map[string]string{"classifier": "classify"}
			if err := organizeOnce(t, s); err != nil {
				t.Fatal(err)
			}
			if len(kr.got) != 0 || len(classifier.got) != 2 || !strings.Contains(classifier.got[1], tc.says) {
				t.Errorf("submitted %+v; the classifier heard %q, want it told %q", kr.got, classifier.got, tc.says)
			}
		})
	}
}

// TestARequestKnowledgeRuntimeCannotCarryOutFailsTheRun: what is no
// rejection, but Knowledge Runtime failing, is not the member's to mend.
func TestARequestKnowledgeRuntimeCannotCarryOutFailsTheRun(t *testing.T) {
	classifier := publishing(`[{"base": "3", "reason": "failed", "ops": [` + verify + `]}]`)
	if err := organizeOnce(t, intakeSpace(t, classifier, &changes{})); err == nil || !strings.Contains(err.Error(), "the disk is full") {
		t.Errorf("the run ended with %v, want it failed as Knowledge Runtime did", err)
	}
}

// TestAMemberWithNoReceiptsIsRefused: a space whose intake could not tell a
// member what was rejected, or check it against a contract, is refused
// before it runs.
func TestAMemberWithNoReceiptsIsRefused(t *testing.T) {
	s := intakeSpace(t, &member{}, &changes{})
	s.Receipts = nil
	if err := organizeOnce(t, s); err == nil || !strings.Contains(err.Error(), "classifier publishes change requests") {
		t.Errorf("organized with %v, want it refused", err)
	}
	s.Receipts = map[string]string{"classifier": "receipts.classifier"}
	s.Assembly.Topics["receipts.classifier"] = collaboration.Topic{Publishers: []string{"intake"}, Subscribers: []string{"classifier", "relater"}}
	if err := organizeOnce(t, s); err == nil || !strings.Contains(err.Error(), "of its own") {
		t.Errorf("organized with %v, want receipts others hear refused", err)
	}
	s.Assembly.Topics["receipts.classifier"] = collaboration.Topic{Publishers: []string{"intake"}, Subscribers: []string{"classifier"}}
	s.Receipts, s.Changes = map[string]string{"classifier": "receipts.classifier"}, nil
	if err := organizeOnce(t, s); err == nil {
		t.Error("organized with no Changes to submit to")
	}
	s.Changes, s.Contracts = &changes{}, krunner.Contracts{"classify": {Ops: []string{"verify node"}}}
	if err := organizeOnce(t, s); err == nil || !strings.Contains(err.Error(), "no task with a contract") {
		t.Errorf("organized with %v, want a member with no task refused where contracts are", err)
	}
}

var _ harness.Harness = intake{}
