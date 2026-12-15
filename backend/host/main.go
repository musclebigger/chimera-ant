// Command host is the fuwalls backend service: it stores orchestration
// assemblies and prompt fragments, test-runs draft assemblies in a copy of a
// workspace, keeping what each run leaves, and publishes them. It serves a
// JSON API on a local address.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8787", "address to serve the API on")
	data := flag.String("data", "data", "data directory")
	flag.Parse()
	if err := run(*addr, *data); err != nil {
		log.Fatal(err)
	}
}

// run serves until interrupted, then stops taking requests and lets every
// test run and deployment task still going cancel and wind down.
func run(addr, data string) error {
	s, err := newServer(data, builtinKinds())
	if err != nil {
		return err
	}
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
