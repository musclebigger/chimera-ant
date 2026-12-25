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

// errIntake is wrapped by the error of a run whose intake could not go on:
// Knowledge Runtime could not carry out a change request, or the bus refused
// a receipt. That is no member's to mend, and stops the run.
var errIntake = errors.New("semanticagents: the intake could not go on")

func (in intake) Run(ctx context.Context, req harness.Request) (harness.Response, error) {
	fail := func(err error) (harness.Response, error) {
		err = fmt.Errorf("%w: %w", errIntake, err)
		in.stop(err)
		return harness.Response{}, fmt.Errorf("%w: %w", err, harness.ErrPermanent)
	}
	input := string(req.Input)
	if strings.HasPrefix(input, errorPrefix) {
		return fail(fmt.Errorf("the bus refused its receipts: %s", input))
	}
	// What a member published in the wave is one batch, however many times
	// it published.
	var members []string
	texts := map[string][]string{}
	for _, ev := range collaboration.Events(input) {
		if texts[ev.From] == nil {
			members = append(members, ev.From)
		}
		texts[ev.From] = append(texts[ev.From], ev.Text)
	}
	var replies []string
	for _, member := range members {
		rejected, err := in.take(ctx, member, texts[member])
		if err != nil {
			return fail(fmt.Errorf("%s's change requests: %w", member, err))
		}
		if len(rejected) > 0 {
			// What members and Knowledge Runtime wrote is told as text: no
			// tag of it may end the receipt, or make the reply one the bus
			// refuses.
			body := strings.ReplaceAll(strings.Join(rejected, "\n"), "<", "＜")
			replies = append(replies, fmt.Sprintf("<publish topic=%q>\n%s\n</publish>", in.space.Receipts[member], body))
		}
	}
	if len(replies) == 0 {
		return harness.Response{Output: []byte("变更请求都已生效。")}, nil
	}
	return harness.Response{Output: []byte(strings.Join(replies, "\n"))}, nil
}

// take submits the change requests member wrote in texts, in order, as one
// batch, numbered across them, and returns why each rejected was. A request is taken as made on the last of
// the versions its batch committed one after another from the version it
// names, so that what its own requests changed before is no conflict; what
// another committed in between still is. It fails only when Knowledge
// Runtime cannot carry a request out.
func (in intake) take(ctx context.Context, member string, texts []string) ([]string, error) {
	caller := semantic.Caller{Role: semantic.RoleSemanticAgents, Name: member}
	committed := map[runtime.Version]bool{} // by the batch
	rebase := func(base runtime.Version) runtime.Version {
		for committed[base+1] {
			base++
		}
		return base
	}
	var rejected []string
	n, accepted := 0, 0 // requests read, and taken
	for i, text := range texts {
		subs, err := runtime.ParseSubmissions(text)
		if err != nil {
			rejected = append(rejected, fmt.Sprintf("- 第 %d 次发布：%s", i+1, err))
			continue
		}
		for _, sub := range subs {
			n++
			why, version, err := in.submit(ctx, caller, sub, rebase)
			switch {
			case err != nil:
				return nil, err
			case why != "":
				rejected = append(rejected, fmt.Sprintf("- 第 %d 个（%s）：%s", n, brief(sub.Reason), why))
				continue
			case version > 0:
				committed[version] = true
			}
			accepted++
		}
	}
	if len(rejected) == 0 {
		return nil, nil
	}
	return append([]string{receiptHead(accepted)}, rejected...), nil
}

// submit submits sub as caller, its base as rebase says, and returns why it
// was rejected, or the version it committed, if it changed anything.
func (in intake) submit(ctx context.Context, caller semantic.Caller, sub runtime.Submission, rebase func(runtime.Version) runtime.Version) (string, runtime.Version, error) {
	req, err := sub.Request(in.run)
	if err != nil {
		return err.Error(), 0, nil
	}
	req.Key = in.key(caller.Name, req)
	if in.space.Contracts != nil {
		verbs := make([]string, len(req.Ops))
		for i, op := range req.Ops {
			verbs[i] = op.Verb()
		}
		if err := in.space.Contracts.Check(in.space.Tasks[caller.Name], verbs); err != nil {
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

// key is the idempotency key of the request member submits in the run, as it
// wrote it, before any rebase: the same request delivered again is the same,
// however its fields were ordered; made again on another base, it is
// another, which a rejection does not stand in for.
func (in intake) key(member string, req runtime.ChangeRequest) string {
	type op struct {
		Verb string
		Op   semantic.Op
	}
	ops := make([]op, len(req.Ops))
	for i, o := range req.Ops {
		ops[i] = op{o.Verb(), o}
	}
	data, _ := json.Marshal(struct { // the operations are of plain fields: they marshal
		Base      runtime.Version
		Reason    string
		Evidence  []string
		Ops       []op
		Proposals []runtime.Proposal
	}{req.Base, req.Reason, req.Evidence, ops, req.Proposals})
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

func receiptHead(accepted int) string {
	return fmt.Sprintf("你发布的变更请求有下面这些被 Knowledge Runtime 拒绝，没有生效，它们带的提议也不会带到下一层；其余 %d 个已生效。"+
		"改好后重新发布被拒的请求，base 写你重新读到的语义版本：", accepted)
}
