package app

import (
	"context"
	"errors"
	"net"
	"time"

	httptransport "github.com/gustavoz65/jarvis-agent/internal/transport/http"
)

// Serve answers HTTP on ln until ctx ends, and with work also processes the queues. Then it returns
// the runs in progress to the queue and closes the connections.
func (a *App) Serve(ctx context.Context, ln net.Listener, work bool) error {
	srv := httptransport.NewServer("", a.Handler())
	requests, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv.BaseContext = func(net.Listener) context.Context { return requests }
	working, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	worked := make(chan struct{})
	go func() {
		defer close(worked)
		if work {
			a.Work(working)
		}
	}()
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	a.Log.InfoContext(ctx, "api listening", "addr", ln.Addr().String(), "version", Version)

	select {
	case err := <-failed:
		stopWork()
		<-worked
		return err
	case <-ctx.Done():
	}
	a.Log.Info("shutting down")
	drain, cancel := context.WithTimeout(context.Background(), a.Config.HTTP.ShutdownTimeout)
	defer cancel()
	// Runs go back to the queue first: that ends the streams that follow them. Whatever else is still
	// open after a few seconds, such as a stream of a run of another process, is cut.
	stopWork()
	err := a.Runner.Shutdown(drain)
	time.AfterFunc(5*time.Second, endRequests)
	err = errors.Join(err, srv.Shutdown(drain))
	select {
	case <-worked:
	case <-drain.Done():
	}
	return err
}
