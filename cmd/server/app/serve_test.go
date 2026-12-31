package app

import (
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"
)

// A stop lets the request in flight finish, then serve returns (for Shutdown
// to journal the sessions and keep the ground) and nothing new is taken.
func TestAStopFinishesRequestsThenReturns(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		time.Sleep(300 * time.Millisecond)
		io.WriteString(w, "done")
	})}
	stop := make(chan os.Signal, 1)
	returned := make(chan error, 1)
	go func() { returned <- serve(srv, func() error { return srv.Serve(ln) }, stop, 5*time.Second) }()

	url := "http://" + ln.Addr().String()
	got := make(chan string, 1)
	go func() {
		resp, err := http.Get(url)
		if err != nil {
			got <- "error: " + err.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		got <- string(b)
	}()
	<-entered
	stop <- syscall.SIGTERM

	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve didn't return after the stop")
	}
	if body := <-got; body != "done" {
		t.Fatalf("the request in flight got %q", body)
	}
	if _, err := http.Get(url); err == nil {
		t.Fatal("a request was taken after the stop")
	}
}

// A request that runs past the drain time doesn't hold the stop.
func TestAStopDoesntWaitForever(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})}
	defer close(release)
	stop := make(chan os.Signal, 1)
	returned := make(chan error, 1)
	go func() { returned <- serve(srv, func() error { return srv.Serve(ln) }, stop, 200*time.Millisecond) }()
	go http.Get("http://" + ln.Addr().String())
	<-entered
	stop <- os.Interrupt
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("a stuck request held the stop")
	}
}
