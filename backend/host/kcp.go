package main

import (
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"knowledge/runner"
	"knowledge/runtime"
	"knowledge/semantic"
	"oversight/kcp"
)

// Knowledge Control Plane (#12): people see the semantic layer of the
// knowledge database this service is given, at its versions, and correct it
// through the one way Knowledge Runtime takes corrections. Its answers carry
// Knowledge Runtime's objects as Knowledge Runtime keeps them, field names
// and all.

// errKCPUnavailable is wrapped by the error of using the control plane while
// its knowledge database could not be opened.
var errKCPUnavailable = errors.New("the knowledge control plane is unavailable")

// errConflicting is wrapped by the error of a request at odds with what is on
// record, such as a correction under the idempotency key of another.
var errConflicting = errors.New("at odds with what is on record")

// errNotJSON and errOtherOrigin are wrapped by the errors of a change
// another site could have made a browser send: a correction not sent as JSON,
// which a page may send anywhere without asking, or a change from an origin
// not trusted.
var (
	errNotJSON     = errors.New("a correction is sent as application/json")
	errOtherOrigin = errors.New("a change is taken only from a trusted origin")
)

// fromPanel reports, as an error, whether r may be a correction another site
// made a browser send in a person's name: it is taken only as JSON, which a
// page elsewhere cannot send without the browser asking first, and, when the
// browser says where it comes from, only from an origin trusted. Comparing
// the origin with the request's Host would not do: a site pointing a name of
// its own at this service (DNS rebinding) makes the two agree.
func (s *server) fromPanel(r *http.Request) error {
	return s.fromTrusted(r, "application/json", errNotJSON)
}

// fromTrusted reports, as an error, whether r may be a change another site
// made a browser send in a person's name: it is taken only as media, a type
// a page elsewhere cannot send without the browser asking first (notMedia
// otherwise), and, when the browser says where it comes from, only from an
// origin trusted.
func (s *server) fromTrusted(r *http.Request, media string, notMedia error) error {
	if got, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || got != media {
		return notMedia
	}
	if origin := r.Header.Get("Origin"); origin != "" && !s.trusted(origin) {
		return fmt.Errorf("%w, not %s", errOtherOrigin, origin)
	}
	return nil
}

// trusted reports whether origin is one the panel is served from: on this
// machine, by name or loopback address, or one the service was told to trust.
func (s *server) trusted(origin string) bool {
	if slices.Contains(s.origins, origin) {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}

// panel returns the control plane, or says why there is none.
func (s *server) panel() (*kcp.Panel, error) {
	if s.kcp == nil {
		return nil, fmt.Errorf("%w: %v", errKCPUnavailable, s.kcpDown)
	}
	return s.kcp, nil
}

// panelRead answers a read of the control plane p: whichever knowledge
// database it is over, the read is the same.
type panelRead func(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error

// panelReads are the reads of a control plane, by the last segment of their
// path. None writes.
var panelReads = map[string]panelRead{
	"overview":    kcpOverview,
	"objects":     kcpObjects,
	"object":      kcpObject,
	"graph":       kcpGraph,
	"diff":        kcpDiff,
	"runs":        kcpRuns,
	"corrections": kcpCorrections,
}

// overDefault answers read over the knowledge database this service is given.
func (s *server) overDefault(read panelRead) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.panel()
		if err != nil {
			return err
		}
		return read(p, w, r)
	}
}

// kcpError is err as this service answers it.
func kcpError(err error) error {
	switch {
	case errors.Is(err, kcp.ErrInvalid), errors.Is(err, semantic.ErrInvalid):
		return fmt.Errorf("%w: %w", errInvalid, err)
	case errors.Is(err, semantic.ErrNotFound), errors.Is(err, runtime.ErrNoVersion):
		return fmt.Errorf("%w: %w", errNotFound, err)
	case errors.Is(err, runtime.ErrKeyReused):
		return fmt.Errorf("%w: %w", errConflicting, err)
	}
	return err
}

// version reads the version named by the query parameter, Latest if there is
// none.
func version(r *http.Request, name string) (runtime.Version, error) {
	given := r.URL.Query().Get(name)
	if given == "" {
		return runtime.Latest, nil
	}
	v, err := strconv.ParseInt(given, 10, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("%w: %s is a semantic version, a number from 0, not %q", errInvalid, name, given)
	}
	return runtime.Version(v), nil
}

func kcpOverview(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	o, err := p.Overview(r.Context())
	if err != nil {
		return kcpError(err)
	}
	return writeJSON(w, http.StatusOK, o)
}

func (s *server) kcpScopes(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, kcp.Scopes())
}

func kcpObjects(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	v, err := version(r, "version")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	l, err := p.Objects(r.Context(), kcp.Query{Kind: semantic.ObjectKind(q.Get("kind")), Version: v,
		Domain: q.Get("domain"), Index: q.Get("index"), Concept: q.Get("concept"), Text: q.Get("q")})
	if err != nil {
		return kcpError(err)
	}
	l.Items = append([]kcp.Item{}, l.Items...)
	return writeJSON(w, http.StatusOK, l)
}

func kcpObject(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	v, err := version(r, "version")
	if err != nil {
		return err
	}
	// The ID is a query parameter, not a path segment: any string is an ID,
	// ".", ".." and escapes included, and a path would normalize them.
	q := r.URL.Query()
	if q.Get("id") == "" {
		return fmt.Errorf("%w: an object is named by its kind and id", errInvalid)
	}
	d, err := p.Object(r.Context(), semantic.ObjectKind(q.Get("kind")), q.Get("id"), v)
	if err != nil {
		return kcpError(err)
	}
	d.History = append([]runtime.Change{}, d.History...)
	return writeJSON(w, http.StatusOK, d)
}

// count reads the number the query parameter gives, 0 if none.
func count(r *http.Request, name string) (int, error) {
	given := r.URL.Query().Get(name)
	if given == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(given)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %s is a number from 0, not %q", errInvalid, name, given)
	}
	return n, nil
}

func kcpGraph(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	v, err := version(r, "version")
	if err != nil {
		return err
	}
	depth, err := count(r, "depth")
	if err != nil {
		return err
	}
	limit, err := count(r, "limit")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	g, err := p.Graph(r.Context(), kcp.GraphQuery{Version: v, Domain: q.Get("domain"), Index: q.Get("index"), Concept: q.Get("concept"),
		Focus: q.Get("focus"), Depth: depth, Limit: limit})
	if err != nil {
		return kcpError(err)
	}
	g.Vertices, g.Edges = append([]kcp.Vertex{}, g.Vertices...), append([]kcp.Edge{}, g.Edges...)
	return writeJSON(w, http.StatusOK, g)
}

func kcpDiff(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	from, err := version(r, "from")
	if err != nil {
		return err
	}
	if from == runtime.Latest { // not given
		from = runtime.InitialVersion
	}
	until, err := version(r, "until")
	if err != nil {
		return err
	}
	limit, err := count(r, "limit")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	d, err := p.Diff(r.Context(), kcp.DiffQuery{Run: q.Get("run"), Status: runtime.Status(q.Get("status")), From: from, Until: until,
		Kind: semantic.ObjectKind(q.Get("kind")), Object: q.Get("object"), Type: runtime.ChangeType(q.Get("type")), Limit: limit})
	if err != nil {
		return kcpError(err)
	}
	d.Proposals = append([]kcp.Proposal{}, d.Proposals...)
	return writeJSON(w, http.StatusOK, d)
}

func kcpRuns(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	runs, err := p.Runs(r.Context())
	if err != nil {
		return kcpError(err)
	}
	return writeJSON(w, http.StatusOK, append([]runner.RunRecord{}, runs...))
}

func kcpCorrections(p *kcp.Panel, w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	records, err := p.Corrections(r.Context(), runtime.CorrectionFilter{Run: q.Get("run"), Status: runtime.CorrectionStatus(q.Get("status"))})
	if err != nil {
		return kcpError(err)
	}
	return writeJSON(w, http.StatusOK, append([]runtime.CorrectionRecord{}, records...))
}

func (s *server) kcpContracts(w http.ResponseWriter, _ *http.Request) error {
	contracts, err := kcp.Contracts()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, contracts)
}

// kcpCorrect takes a person's correction in. One recorded is answered with
// its receipt, whatever came of it: that it took effect, changed nothing, was
// refused or conflicted is the receipt's to say, and the correction's record
// keeps it. One that could not be recorded is answered with why.
func (s *server) kcpCorrect(w http.ResponseWriter, r *http.Request) error {
	p, err := s.panel()
	if err != nil {
		return err
	}
	if err := s.fromPanel(r); err != nil {
		return err
	}
	var c kcp.Correction
	if err := decode(w, r, &c); err != nil {
		return err
	}
	receipt, err := p.Correct(r.Context(), c)
	if receipt.Request == nil {
		return kcpError(err)
	}
	return writeJSON(w, http.StatusOK, receipt)
}
