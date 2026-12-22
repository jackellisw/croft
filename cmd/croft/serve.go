package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/signal"
	"strconv"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/web"
)

// serve shows the page until someone stops it.
func serve(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	port := flags.Uint("port", 4747, "")
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	page, built := web.Page()
	if !built {
		_, _ = fmt.Fprintln(errOut, "This copy of Croft has no page in it. Run npm ci and npm run build in the web folder, then build Croft again.")
		return 2
	}

	// Only this machine can connect. Opening it to the network needs a login first.
	address := net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(*port), 10))
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't use port %d: %v\nChoose another with --port.\n", *port, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, stops...)
	defer stop()
	work, err := newDesk(ctx, *keysFile)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft can't start:", err)
		return 2
	}
	server := &http.Server{
		Handler: api.Handler(func(ctx context.Context, readMedia bool) (overview.Overview, error) {
			report, err := look(ctx, *keysFile, readMedia)
			if err != nil {
				return overview.Overview{}, err
			}
			return overview.Build(report, time.Now()), nil
		}, work, page),
		ReadHeaderTimeout: 5 * time.Second,
		// Stopping Croft also stops a check that is under way.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	_, _ = fmt.Fprintf(out, "Croft is at http://localhost:%d\nPress Ctrl+C to stop it. Your apps keep running.\n", listener.Addr().(*net.TCPAddr).Port)

	select {
	case err = <-failed:
	case <-ctx.Done():
		grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = server.Shutdown(grace)
	}
	stop()
	work.Wait() // A plan that is running finishes its step and puts things back.
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		_, _ = fmt.Fprintln(errOut, "Croft stopped:", err)
		return 1
	}
	return 0
}
