// Command host is the fuwalls backend service: it stores orchestration
// assemblies and prompt fragments, test-runs draft assemblies in a copy of a
// workspace, keeping what each run leaves, and publishes them. It serves a
// JSON API on a local address, Knowledge Control Plane's over a knowledge
// database among it.
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"knowledge/runtime"
	knowledgesql "knowledge/runtime/sqlite"
	"oversight/kcp"
	"oversight/kcp/tools"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "kcp-tools" {
		if err := serveTools(os.Args[2:], os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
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
	flag.Parse()
	if err := run(*addr, *data, *knowledge, origins, assistant); err != nil {
		log.Fatal(err)
	}
}

// run serves until interrupted, then stops taking requests and lets every
// test run still going cancel and wind down.
func run(addr, data, knowledge string, origins []string, assistant assistantConfig) error {
	s, err := newServer(data, knowledge, builtinKinds())
	if err != nil {
		return err
	}
	s.origins, s.assistantConfig = origins, assistant
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		// Interrupting ends open event streams too.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	served := make(chan error, 1)
	go func() { served <- srv.ListenAndServe() }()
	log.Printf("serving on http://%s with data in %s", addr, data)

	select {
	case err := <-served:
		return err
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
