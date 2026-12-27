// Command host is the fuwalls backend service: it stores orchestration
// assemblies and prompt fragments, test-runs draft assemblies in a copy of a
// workspace, keeping what each run leaves, and publishes them. It serves a
// JSON API on a local address, Knowledge Control Plane's over a knowledge
// database among it. Started with a tool server's name first, it serves the
// tools of that name over MCP on its stdio instead, for the agents it runs:
// kcp-tools, the Knowledge Control Plane assistant's; taskpack-tools, a
// task's external test task package; knowledge-tools, the semantic layer Task
// Agents ask of; semantic-tools, the semantic layer Semantic Agents read.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"entry/taskpack"
	"semanticagents"
	"taskagents"

	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"oversight/kcp"
	"oversight/kcp/tools"
)

// toolServers are the tool servers the service is, started with one's name
// first: each serves on the stdio of the agent that starts it.
var toolServers = map[string]func(args []string) error{
	"kcp-tools":       func(args []string) error { return serveTools(args, os.Stdin, os.Stdout) },
	"taskpack-tools":  func(args []string) error { return serveTaskPack(args, os.Stdin, os.Stdout) },
	"knowledge-tools": func(args []string) error { return serveKnowledge(args, os.Stdin, os.Stdout) },
	"semantic-tools":  func(args []string) error { return serveLayer(args, os.Stdin, os.Stdout) },
}

func main() {
	if len(os.Args) > 1 {
		if serve, ok := toolServers[os.Args[1]]; ok {
			if err := serve(os.Args[2:]); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	addr := flag.String("addr", "127.0.0.1:8787", "address to serve the API on")
	data := flag.String("data", "data", "data directory")
	knowledge := flag.String("knowledge", "", "knowledge database Knowledge Control Plane serves (default knowledge.db in the data directory)")
	var origins []string
	flag.Func("origin", "an origin, beside this machine's, Knowledge Control Plane takes corrections from, such as https://panel.example (repeatable)", func(o string) error {
		origins = append(origins, o)
		return nil
	})
	var assistant assistantConfig
	flag.StringVar(&assistant.Credential, "assistant-credential", "", "the credential, in credentials.json, the Knowledge Control Plane assistant runs with (Claude Code)")
	flag.StringVar(&assistant.Model, "assistant-model", "", "the model the Knowledge Control Plane assistant runs on, through its credential")
	var evaluation evaluationConfig
	flag.StringVar(&evaluation.TaskAgents, "task-agents", "", "the published assembly the Task Agents of the Evaluation run on; with -workers and -semantic, the Task Board hands its tasks over")
	flag.StringVar(&evaluation.Workers, "workers", "", "the published assembly the Worker groups of the Evaluation run on")
	flag.StringVar(&evaluation.Semantic, "semantic", "", "the published assembly Semantic Agents of the Evaluation run on")
	flag.IntVar(&evaluation.WorkerGroups, "worker-groups", 2, "how many Worker groups of the Evaluation work at once")
	flag.StringVar(&evaluation.Harbor, "harbor", "", "the harbor command that scores an answer by its task's verifier; without it, a scored task fails")
	flag.Parse()
	if err := run(*addr, *data, *knowledge, origins, assistant, evaluation); err != nil {
		log.Fatal(err)
	}
}

// run serves until interrupted, handing the Task Board's tasks over to the
// Evaluation, if evaluation describes one, then stops taking requests and
// lets every test run and Evaluation still going cancel and wind down.
func run(addr, data, knowledge string, origins []string, assistant assistantConfig, evaluation evaluationConfig) error {
	s, err := newServer(data, knowledge, builtinKinds())
	if err != nil {
		return err
	}
	s.origins, s.assistantConfig = origins, assistant
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	e, err := s.evaluation(evaluation)
	if err != nil {
		return errors.Join(fmt.Errorf("the Evaluation cannot run: %w", err), s.shutdown(ctx))
	}
	// Bound before anything is handed over: a service that cannot serve
	// leaves every task as it was.
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return errors.Join(err, s.shutdown(ctx))
	}
	if err := s.handOver(ctx, e); err != nil {
		return errors.Join(fmt.Errorf("the Evaluation cannot run: %w", err), l.Close(), s.shutdown(ctx))
	}
	srv := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		// Interrupting ends open event streams too.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(l) }()
	log.Printf("serving on http://%s with data in %s", addr, s.data)

	select {
	case err := <-served:
		// What goes on winds down all the same.
		stop()
		wind, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return errors.Join(err, s.shutdown(wind))
	case <-ctx.Done():
	}
	log.Print("stopping")
	wind, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return errors.Join(srv.Shutdown(wind), s.shutdown(wind))
}

// serveTools serves the Knowledge Control Plane assistant's tools over MCP,
// reading in and answering on out, over the knowledge database args name with
// -knowledge: the assistant's agent starts it on its stdio, as the service's
// own executable, with "kcp-tools" first.
func serveTools(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("kcp-tools", flag.ContinueOnError)
	knowledge := fs.String("knowledge", "", "knowledge database to serve")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *knowledge == "" {
		return errors.New("kcp-tools: -knowledge names the knowledge database")
	}
	store, err := knowledgesql.Open(*knowledge)
	if err != nil {
		return err
	}
	rt := runtime.New(store)
	defer rt.Close()
	return tools.Serve(context.Background(), kcp.New(rt), in, out)
}

// serveTaskPack serves a task the tools of its external test task package
// over MCP, reading in and answering on out: the package in the directory
// args name with -package, granting the task the data sources -grant lists,
// comma-separated, and no other, and counting its queries in the file -usage
// names, if it does, across every time it is started. The agent working on
// the task starts it on its stdio, as the service's own executable, with
// "taskpack-tools" first.
func serveTaskPack(args []string, in io.ReadCloser, out io.WriteCloser) error {
	fs := flag.NewFlagSet("taskpack-tools", flag.ContinueOnError)
	dir := fs.String("package", "", "the task package's directory")
	grant := fs.String("grant", "", "the data sources the task may read, comma-separated")
	usage := fs.String("usage", "", "the file the task's queries are counted in, across every time it is started (default: counted in this one alone)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *grant == "" {
		return errors.New("taskpack-tools: -package names the task package's directory, -grant the data sources the task may read")
	}
	return taskpack.Serve(context.Background(), *dir, taskpack.Task{Sources: strings.Split(*grant, ","), Usage: *usage}, in, out)
}

// serveKnowledge serves Task Agents the semantic layer to ask of over MCP,
// reading in and answering on out: that of the knowledge database args name
// with -knowledge, opened to read alone, at the semantic version -version,
// for as many asks as -max-asks, counted in the file -usage names across
// every server one decision's members start, and those that read it in the
// file -reads names, which an answer rests on. An asker of Task Agents
// starts it on its stdio, as the service's own executable, with
// "knowledge-tools" first.
func serveKnowledge(args []string, in io.ReadCloser, out io.WriteCloser) error {
	fs := flag.NewFlagSet("knowledge-tools", flag.ContinueOnError)
	knowledge := fs.String("knowledge", "", "the knowledge database")
	version := fs.Int64("version", 0, "the semantic version asked of")
	maxAsks := fs.Int("max-asks", 0, "how many asks one decision may make")
	usage := fs.String("usage", "", "the file the decision's asks are counted in")
	reads := fs.String("reads", "", "the file the asks that read the semantic layer are counted in")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *knowledge == "" || *version <= 0 || *maxAsks <= 0 || *usage == "" || *reads == "" {
		return errors.New("knowledge-tools: -knowledge, -version, -max-asks, -usage and -reads are required")
	}
	store, err := knowledgesql.OpenReadOnly(*knowledge)
	if err != nil {
		return err
	}
	rt := runtime.New(store)
	defer rt.Close()
	k := taskagents.Knowledge{Runtime: rt, Version: runtime.Version(*version), MaxAsks: *maxAsks, Usage: *usage, Reads: *reads}
	return taskagents.ServeKnowledge(context.Background(), k, in, out)
}

// serveLayer serves Semantic Agents the semantic layer to read over MCP,
// reading in and answering on out: that of the knowledge database args name
// with -knowledge, opened to read alone, each tool reading its latest
// version, and, if -inherited names a file, the ontology package the run
// drafts its ontology from, read from it on each call: the package may be
// written there after the tools start, and no file there is no package, but
// the file's directory must be. A member of Semantic Agents starts it on its
// stdio, as the service's own executable, with "semantic-tools" first.
func serveLayer(args []string, in io.ReadCloser, out io.WriteCloser) error {
	fs := flag.NewFlagSet("semantic-tools", flag.ContinueOnError)
	knowledge := fs.String("knowledge", "", "the knowledge database")
	inherited := fs.String("inherited", "", "the file the ontology package the run drafts from is written to, read on each call: none there is no package (default: the run drafts from none)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *knowledge == "" {
		return errors.New("semantic-tools: -knowledge names the knowledge database")
	}
	if *inherited != "" {
		if dir, err := os.Stat(filepath.Dir(*inherited)); err != nil || !dir.IsDir() {
			return fmt.Errorf("semantic-tools: -inherited %s is in no directory", *inherited)
		}
	}
	store, err := knowledgesql.OpenReadOnly(*knowledge)
	if err != nil {
		return err
	}
	rt := runtime.New(store)
	defer rt.Close()
	return semanticagents.ServeLayer(context.Background(), rt, *inherited, in, out)
}
