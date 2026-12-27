package main

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// hub passes each new payment to every open browser stream.
type hub struct {
	mu      sync.Mutex
	viewers map[chan []byte]struct{}
}

func newHub() *hub { return &hub{viewers: map[chan []byte]struct{}{}} }

func (h *hub) join() chan []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	viewer := make(chan []byte, 64)
	h.viewers[viewer] = struct{}{}
	return viewer
}

func (h *hub) leave(viewer chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.viewers[viewer]; ok {
		delete(h.viewers, viewer)
		close(viewer)
	}
}

// send never waits. A viewer too slow to keep up is disconnected, and reloads when it returns.
func (h *hub) send(message []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for viewer := range h.viewers {
		select {
		case viewer <- message:
		default:
			delete(h.viewers, viewer)
			close(viewer)
		}
	}
}

// stream writes server-sent events until the browser leaves or its session would have expired.
func (h *hub) stream(w http.ResponseWriter, r *http.Request, _ user) {
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")

	viewer := h.join()
	defer h.leave(viewer)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil || controller.Flush() != nil {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	// Reconnecting makes the token be checked again.
	limit := time.NewTimer(10 * time.Minute)
	defer limit.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-limit.C:
			return
		case <-heartbeat.C:
			_, err = fmt.Fprint(w, ": still here\n\n")
		case message, open := <-viewer:
			if !open {
				return
			}
			_, err = fmt.Fprintf(w, "data: %s\n\n", message)
		}
		if err != nil || controller.Flush() != nil {
			return
		}
	}
}
