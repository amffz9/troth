//go:build devserver

package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"time"
)

// ServeDev serves the window and the same call protocol the desktop window
// uses, over HTTP on a loopback address. It exists for development and for the
// window's browser tests only, and is compiled in only with -tags devserver.
func ServeDev(ctx context.Context, addr string, bridge *Bridge, dist fs.FS, ready func(url string)) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if parsed := net.ParseIP(host); parsed == nil || !parsed.IsLoopback() {
		return errors.New("the development server listens on a loopback address only")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	bound := listener.Addr().String()
	mux := http.NewServeMux()
	mux.Handle("/", Assets(dist))
	mux.HandleFunc("POST /wails/runtime", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != bound || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+bound) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Object int `json:"object"`
			Method int `json:"method"`
			Args   struct {
				MethodName string            `json:"methodName"`
				Args       []json.RawMessage `json:"args"`
			} `json:"args"`
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if json.Unmarshal(body, &req) != nil || req.Object != 0 || req.Method != 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var out any
		switch req.Args.MethodName {
		case "troth/internal/shell.Service.Invoke":
			var method string
			var raw json.RawMessage
			if len(req.Args.Args) > 0 {
				_ = json.Unmarshal(req.Args.Args[0], &method)
			}
			if len(req.Args.Args) > 1 {
				raw = req.Args.Args[1]
			}
			out = bridge.Invoke(r.Context(), method, raw)
		case "troth/internal/shell.Service.Events":
			var since uint64
			if len(req.Args.Args) > 0 {
				_ = json.Unmarshal(req.Args.Args[0], &since)
			}
			out = bridge.Events(r.Context(), since, 20*time.Second)
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	ready("http://" + bound + "/")
	err = srv.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
