package semanticagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"collaboration"
	"harness"
	"knowledge/runtime"
	"knowledge/semantic"
)

// Changes is what the intake needs of Knowledge Runtime: to submit a change
// request.
type Changes interface {
	Submit(ctx context.Context, caller semantic.Caller, req runtime.ChangeRequest) (runtime.Receipt, error)
}

// intake is Knowledge Runtime's hand in the space: it takes the change
// requests the members publish, checks each against the contract of the
// task its member is given, submits it to Knowledge Runtime as the run's,
// and publishes what was rejected, and why, to the member that submitted
// it, to wake it to do it again. It calls no model.
type intake struct {
	space *Space
	run   string
	stop  context.CancelCauseFunc // of the collaboration
}

// errIntake is wrapped by the error of a run Knowledge Runtime could not
// carry out a change request of: that is no member's to mend, and stops the
// run.
var errIntake = errors.New("semanticagents: Knowledge Runtime could not carry out a change request")

func (in intake) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	var replies []string
	for _, ev := range collaboration.Events(string(req.Input)) {
		rejected, err := in.take(ctx, ev.From, ev.Text)
		if err != nil {
			err = fmt.Errorf("%w: %s's: %w", errIntake, ev.From, err)
			in.stop(err)
			return harness.Response{}, fmt.Errorf("%w: %w", err, harness.ErrPermanent)
		}
		if len(rejected) > 0 {
			replies = append(replies, fmt.Sprintf("<publish topic=%q>\n%s\n</publish>", in.space.Receipts[ev.From], strings.Join(rejected, "\n")))
		}
	}
	if len(replies) == 0 {
		return harness.Response{Output: []byte("变更请求都已生效。")}, nil
	}
	return harness.Response{Output: []byte(strings.Join(replies, "\n"))}, nil
}

// take submits the change requests member wrote in text, in order, and
// returns why each rejected was. A request made on the version the member's
// batch began on is taken as made on the last its batch committed, so that
// what its own requests changed before is no conflict. It fails only when
// Knowledge Runtime cannot carry a request out.
func (in intake) take(ctx context.Context, member, text string) ([]string, error) {
	subs, err := runtime.ParseSubmissions(text)
	if err != nil {
		return []string{receiptHead(1, 0), "- " + err.Error()}, nil
	}
	caller := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: member}
	var began, last runtime.Version
	if len(subs) > 0 {
		began, _ = runtime.ParseVersion(subs[0].Base) // one that is no version is rejected as it is submitted
	}
	rebase := func(base runtime.Version) runtime.Version {
		if base == began && last > base {
			return last
		}
		return base
	}
	var rejected []string
	for i, sub := range subs {
		why, version, err := in.submit(ctx, caller, sub, rebase)
		switch {
		case err != nil:
			return nil, err
		case why != "":
			rejected = append(rejected, fmt.Sprintf("- 第 %d 个（%s）：%s", i+1, brief(sub.Reason), why))
		default:
			last = max(last, version)
		}
	}
	if len(rejected) == 0 {
		return nil, nil
	}
	return append([]string{receiptHead(len(rejected), len(subs)-len(rejected))}, rejected...), nil
}

// submit submits sub as caller, its base as rebase says, and returns why it
// was rejected, or the version it committed, if it changed anything.
func (in intake) submit(ctx context.Context, caller semantic.Caller, sub runtime.Submission, rebase func(runtime.Version) runtime.Version) (string, runtime.Version, error) {
	req, err := sub.Request(in.run, in.key(caller.Name, sub))
	if err != nil {
		return err.Error(), 0, nil
	}
	if task, ok := in.space.Tasks[caller.Name]; ok && in.space.Contracts != nil {
		verbs := make([]string, len(req.Ops))
		for i, op := range req.Ops {
			verbs[i] = op.Verb()
		}
		if err := in.space.Contracts.Check(task, verbs); err != nil {
			return err.Error(), 0, nil
		}
	}
	req.Base = rebase(req.Base)
	rc, err := in.space.Changes.Submit(ctx, caller, req)
	switch {
	case rc.Request != nil && rc.Request.Status == runtime.Rejected:
		return rc.Request.Result, 0, nil
	case rc.Request == nil && errors.Is(err, semantic.ErrInvalid):
		return err.Error(), 0, nil
	case err != nil:
		return "", 0, err
	case rc.Request.Status != runtime.Committed:
		return "", 0, nil
	}
	return "", rc.Request.Version, nil
}

// key is the idempotency key of what member submits in the run: the same
// request submitted again, on whatever base, is the same.
func (in intake) key(member string, sub runtime.Submission) string {
	sub.Base = ""
	data, _ := json.Marshal(sub) // a submission is of plain fields: it marshals
	sum := sha256.Sum256(data)
	return in.run + "/" + member + "/" + hex.EncodeToString(sum[:8])
}

// brief is the start of a request's reason, enough for its member to tell
// which request it is.
func brief(reason string) string {
	const most = 30
	if r := []rune(reason); len(r) > most {
		return string(r[:most]) + "…"
	}
	return reason
}

func receiptHead(rejected, accepted int) string {
	return fmt.Sprintf("你发布的变更请求有 %d 个被 Knowledge Runtime 拒绝，没有生效，它们带的提议也不会带到下一层；其余 %d 个已生效。"+
		"改好后重新发布被拒的请求，base 写你重新读到的语义版本：", rejected, accepted)
}
