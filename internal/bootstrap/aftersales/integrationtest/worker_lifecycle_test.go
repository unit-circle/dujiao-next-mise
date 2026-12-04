package aftersalesbootstrap_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app"
	aftersalesbootstrap "github.com/dujiao-next/internal/bootstrap/aftersales"
)

// Exercise the actual Runner contract, not just the worker's return value:
// an early nil return cancels the HTTP service and makes health disappear.
func TestAfterSalesWorkerKeepsRunnerHealthAliveUntilCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	httpService := app.NewHTTPService(address, mux)
	worker := aftersalesbootstrap.NewWorker(nil)
	runner := app.NewRunner(httpService, worker)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, time.Second, nil) }()
	t.Cleanup(func() {
		cancel()
		stop, release := context.WithTimeout(context.Background(), time.Second)
		defer release()
		_ = worker.Stop(stop)
		_ = httpService.Stop(stop)
	})
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 200 * time.Millisecond}
	health := func() bool {
		response, e := client.Get("http://" + address + "/health")
		if e != nil {
			return false
		}
		defer response.Body.Close()
		body, e := io.ReadAll(response.Body)
		return e == nil && response.StatusCode == http.StatusOK && string(body) == "ok"
	}
	deadline := time.Now().Add(2 * time.Second)
	for !health() {
		select {
		case err = <-done:
			t.Fatalf("runner exited before health was ready: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("runner health did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Cross several independent HTTP connections; merely observing one startup
	// response could miss the old worker's immediate cancellation race.
	for range 15 {
		select {
		case err = <-done:
			t.Fatalf("worker caused an unsolicited runner shutdown: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if !health() {
			t.Fatal("runner lost health while its context was active")
		}
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatalf("graceful cancellation failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not terminate after cancellation")
	}
	if health() {
		t.Fatal("HTTP service remained open after runner shutdown")
	}
}

func TestAfterSalesWorkerStopBeforeStartAndCanceledStart(t *testing.T) {
	worker := aftersalesbootstrap.NewWorker(nil)
	if err := worker.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Start(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker ignored its canceled startup context")
	}
	for range 2 {
		if err := worker.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
