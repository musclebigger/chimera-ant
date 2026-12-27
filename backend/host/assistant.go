package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"harness"
	"oversight/kcp/tools"
	"workspace"
	"workspace/local"
)

// The Knowledge Control Plane assistant (#12): an agent that serves the
// person at the panel, as they ask about the graph, the way they would ask a
// colleague. It is no part of any assembly: the service runs it itself, with
// a harness kind, credential and model of its own, apart from factory. It can
// do what the person can on the panel, and nothing else: it is given the
// panel's tools alone (oversight/kcp/tools), none of its agent's own, so it
// reads the semantic layer and proposes corrections, which the person
// reviews and submits; it submits nothing itself.
//
// Each conversation is a person's, kept in the data directory: what was said
// and done in it, as events, and the agent's own session, continued question
// after question. One question is answered at a time.

// assistantKind is the harness kind the assistant runs on: the one that can
// be given tools, and only them.
const assistantKind = "claude-code"

// errAssistantUnavailable is wrapped by the error of using the assistant
// while it is not configured or the control plane is unavailable.
var errAssistantUnavailable = errors.New("the knowledge control plane assistant is unavailable")

// errAnswering is wrapped by the error of asking a conversation that is
// still answering the last question.
var errAnswering = errors.New("the assistant is still answering")

// assistantConfig is what the assistant runs as: a credential the service
// keeps, and a model through it.
type assistantConfig struct {
	Credential string
	Model      string
}

// conversationMeta is a conversation as it is listed.
type conversationMeta struct {
	ID      string    `json:"id"`
	Person  string    `json:"person"`
	Created time.Time `json:"created"`
	// Questions counts the questions asked in it so far.
	Questions int `json:"questions"`
	// Answering is set while a question is being answered.
	Answering bool `json:"answering"`
}

// conversation is a conversation the service has open.
type conversation struct {
	meta conversationMeta
	dir  string
	log  *eventLog
	stop context.CancelFunc // set while answering
}

// assistant keeps the conversations of the panel's assistant.
type assistant struct {
	dir string
	ctx context.Context // done when the service stops
	end context.CancelFunc
	wg  sync.WaitGroup

	mu    sync.Mutex
	open  map[string]*conversation
	order []string // the conversations, oldest first
}

func newAssistant(dir string) (*assistant, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	ctx, end := context.WithCancel(context.Background())
	a := &assistant{dir: dir, ctx: ctx, end: end, open: map[string]*conversation{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		c, err := a.load(e.Name())
		if err != nil {
			return nil, fmt.Errorf("assistant conversation %s: %w", e.Name(), err)
		}
		a.open[c.meta.ID] = c
		a.order = append(a.order, c.meta.ID)
	}
	slices.SortFunc(a.order, func(x, y string) int { return a.open[x].meta.Created.Compare(a.open[y].meta.Created) })
	return a, nil
}

func (a *assistant) load(id string) (*conversation, error) {
	dir := filepath.Join(a.dir, id)
	data, err := os.ReadFile(filepath.Join(dir, "conversation.json"))
	if err != nil {
		return nil, err
	}
	c := &conversation{dir: dir}
	if err := json.Unmarshal(data, &c.meta); err != nil {
		return nil, err
	}
	c.meta.Answering = false // a question the service stopped answering is over
	if c.log, err = appendEventLog(filepath.Join(dir, eventsFile)); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *conversation) save() error {
	data, err := json.MarshalIndent(c.meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.dir, "conversation.json"), data, 0o644)
}

// start opens a new conversation of person's.
func (a *assistant) start(person string) (conversationMeta, error) {
	if strings.TrimSpace(person) == "" {
		return conversationMeta{}, fmt.Errorf("%w: a conversation is someone's", errInvalid)
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return conversationMeta{}, err
	}
	c := &conversation{meta: conversationMeta{ID: hex.EncodeToString(id), Person: person, Created: time.Now().UTC()}}
	c.dir = filepath.Join(a.dir, c.meta.ID)
	if err := os.MkdirAll(filepath.Join(c.dir, "work"), 0o755); err != nil {
		return conversationMeta{}, err
	}
	if err := c.save(); err != nil {
		return conversationMeta{}, err
	}
	var err error
	if c.log, err = appendEventLog(filepath.Join(c.dir, eventsFile)); err != nil {
		return conversationMeta{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.open[c.meta.ID] = c
	a.order = append(a.order, c.meta.ID)
	return c.meta, nil
}

// list returns person's conversations, newest first.
func (a *assistant) list(person string) []conversationMeta {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []conversationMeta{}
	for _, id := range slices.Backward(a.order) {
		if c := a.open[id]; c.meta.Person == person {
			out = append(out, c.meta)
		}
	}
	return out
}

func (a *assistant) get(id string) (*conversation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.open[id]
	if !ok {
		return nil, fmt.Errorf("%w: conversation %s", errNotFound, id)
	}
	return c, nil
}

// question is a question to the assistant, with what the person had in view
// as they asked it.
type question struct {
	Text    string `json:"text"`
	Context struct {
		// Version is the version read, if an earlier one: history.
		Version *int64 `json:"version,omitempty"`
		// Focus is the node the graph is drawn around; Domain, Index and
		// Concept its scope.
		Focus   string `json:"focus,omitempty"`
		Domain  string `json:"domain,omitempty"`
		Index   string `json:"index,omitempty"`
		Concept string `json:"concept,omitempty"`
		// Selected is the object selected, if any.
		Selected *struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"selected,omitempty"`
	} `json:"context"`
}

// input is the question as the agent reads it: what the person had in view,
// then what they asked.
func (q question) input() string {
	var seen []string
	if v := q.Context.Version; v != nil {
		seen = append(seen, fmt.Sprintf("读的是历史版本 v%d（只读）", *v))
	} else {
		seen = append(seen, "读的是最新版本")
	}
	if q.Context.Focus != "" {
		seen = append(seen, fmt.Sprintf("图谱以节点 %s 为中心", q.Context.Focus))
	}
	for _, s := range [][2]string{{"语义域", q.Context.Domain}, {"索引", q.Context.Index}, {"概念", q.Context.Concept}} {
		if s[1] != "" {
			seen = append(seen, fmt.Sprintf("图谱的范围是%s %s", s[0], s[1]))
		}
	}
	if s := q.Context.Selected; s != nil {
		seen = append(seen, fmt.Sprintf("选中了 %s %s", s.Kind, s.ID))
	}
	return fmt.Sprintf("（面板上：%s。）\n\n%s", strings.Join(seen, "；"), q.Text)
}

// ask has the assistant answer q in conversation c, in the background, run
// by h with the panel's tools over the knowledge database at knowledge. Its
// question, what the agent says and does, and how it ended go to the
// conversation's events, under the question's number.
func (a *assistant) ask(c *conversation, q question, h harness.Harness, knowledge string) (int, error) {
	if strings.TrimSpace(q.Text) == "" {
		return 0, fmt.Errorf("%w: a question says something", errInvalid)
	}
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	if c.stop != nil {
		a.mu.Unlock()
		return 0, errAnswering
	}
	ctx, stop := context.WithCancel(a.ctx)
	c.stop = stop
	c.meta.Questions++
	c.meta.Answering = true
	n := c.meta.Questions
	saveErr := c.save()
	a.mu.Unlock()
	if saveErr != nil {
		a.finish(c, stop)
		return 0, saveErr
	}
	turn := fmt.Sprintf("q%d", n)
	conversation := harness.Continue
	if n == 1 {
		conversation = harness.Keep
	}
	c.log.add(event{Task: turn, Kind: "question", Data: q.Text, Time: time.Now().UTC()})
	c.log.add(event{Task: turn, Kind: "state.running", Time: time.Now().UTC()})
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.finish(c, stop)
		err := answer(ctx, c, h, harness.Request{
			Input:        []byte(q.input()),
			SystemPrompt: tools.Prompt,
			Tools:        []harness.Tool{{Name: "kcp", Command: self, Args: []string{"kcp-tools", "-knowledge", knowledge}}},
			// What the person can do on the panel, and nothing else.
			ExclusiveTools: true,
			Conversation:   conversation,
			Events: func(ev harness.Event) {
				c.log.add(event{Task: turn, Kind: ev.Kind, Data: string(ev.Data), Time: time.Now().UTC()})
			},
		})
		ev := event{Task: turn, Kind: "state." + endState(err), Time: time.Now().UTC()}
		if err != nil {
			ev.Data = err.Error()
		}
		c.log.add(ev)
	}()
	return n, nil
}

// answer runs h on req in an environment of the conversation's own: an empty
// working directory, and the agent's session kept from one question to the
// next.
func answer(ctx context.Context, c *conversation, h harness.Harness, req harness.Request) error {
	env, err := local.Workspace{Root: filepath.Join(c.dir, "work"), Homes: c.dir}.Open(ctx, workspace.Setup{Home: "home"})
	if err != nil {
		return err
	}
	defer env.Close()
	req.Env = env
	_, err = h.Run(ctx, req)
	return err
}

// finish ends the question being answered in c.
func (a *assistant) finish(c *conversation, stop context.CancelFunc) {
	stop()
	a.mu.Lock()
	defer a.mu.Unlock()
	c.stop = nil
	c.meta.Answering = false
	_ = c.save() // what is listed; the events keep what happened
}

// cancel stops answering the question being answered in c, if one is.
func (a *assistant) cancel(c *conversation) {
	a.mu.Lock()
	stop := c.stop
	a.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// shutdown stops every answer and waits for them, or ctx; then closes the
// conversations' events.
func (a *assistant) shutdown(ctx context.Context) error {
	a.end()
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var errs []error
	for _, c := range a.open {
		errs = append(errs, c.log.close())
	}
	return errors.Join(errs...)
}

// assistantHarness returns the harness the assistant runs on, or says why
// there is none.
func (s *server) assistantHarness() (harness.Harness, error) {
	switch {
	case s.kcp == nil:
		return nil, fmt.Errorf("%w: %v", errAssistantUnavailable, s.kcpDown)
	case s.assistantConfig.Credential == "" || s.assistantConfig.Model == "":
		return nil, fmt.Errorf("%w: start the service with -assistant-credential and -assistant-model", errAssistantUnavailable)
	}
	creds, err := loadCredentials(s.credentialsPath())
	if err != nil {
		return nil, err
	}
	c, ok := creds[s.assistantConfig.Credential]
	if !ok {
		return nil, fmt.Errorf("%w: no credential %q", errAssistantUnavailable, s.assistantConfig.Credential)
	}
	return s.kinds[assistantKind].build(c, s.assistantConfig.Model, nil), nil
}

func (s *server) assistantStatus(w http.ResponseWriter, _ *http.Request) error {
	status := struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason,omitempty"`
		Model     string `json:"model,omitempty"`
	}{Model: s.assistantConfig.Model}
	if _, err := s.assistantHarness(); err != nil {
		status.Reason = err.Error()
	} else {
		status.Available = true
	}
	return writeJSON(w, http.StatusOK, status)
}

func (s *server) listConversations(w http.ResponseWriter, r *http.Request) error {
	return writeJSON(w, http.StatusOK, s.assistant.list(r.URL.Query().Get("person")))
}

func (s *server) startConversation(w http.ResponseWriter, r *http.Request) error {
	if err := s.fromPanel(r); err != nil {
		return err
	}
	var body struct {
		Person string `json:"person"`
	}
	if err := decode(w, r, &body); err != nil {
		return err
	}
	meta, err := s.assistant.start(body.Person)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, meta)
}

func (s *server) conversationEvents(w http.ResponseWriter, r *http.Request) error {
	c, err := s.assistant.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	return streamEvents(w, r, c.log, nil)
}

func (s *server) askAssistant(w http.ResponseWriter, r *http.Request) error {
	if err := s.fromPanel(r); err != nil {
		return err
	}
	c, err := s.assistant.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	var q question
	if err := decode(w, r, &q); err != nil {
		return err
	}
	h, err := s.assistantHarness()
	if err != nil {
		return err
	}
	n, err := s.assistant.ask(c, q, h, s.knowledgePath)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, map[string]int{"question": n})
}

func (s *server) cancelAssistant(w http.ResponseWriter, r *http.Request) error {
	if err := s.fromPanel(r); err != nil {
		return err
	}
	c, err := s.assistant.get(r.PathValue("id"))
	if err != nil {
		return err
	}
	s.assistant.cancel(c)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
