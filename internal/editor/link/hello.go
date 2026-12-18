package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync/atomic"
	"time"

	"troth/internal/editor/lsp"
)

// The hello is one line of JSON each way, before LSP begins. The proxy says
// which protocol versions and capabilities it speaks and where its editor
// lives; Troth picks the highest common version and the common capabilities,
// or answers with an error and closes.

const (
	magic = "editor-link"
	// Version is the highest link protocol version this Troth speaks.
	Version = 1
	// CapLSP: LSP 3.17 with Troth's troth/ methods follows the hello.
	CapLSP = "lsp"

	maxHello     = 4096
	helloTimeout = 3 * time.Second
)

var versions = []int{1}

// ClientHello is the proxy's line.
type ClientHello struct {
	Troth        string     `json:"troth"`
	Versions     []int      `json:"versions"`
	Capabilities []string   `json:"capabilities"`
	Origin       lsp.Origin `json:"origin"`
	Client       string     `json:"client,omitempty"`
}

// ServerHello is Troth's answer.
type ServerHello struct {
	Troth        string   `json:"troth"`
	Version      int      `json:"version,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Server       string   `json:"server,omitempty"`
	Error        string   `json:"error,omitempty"`
}

// readLine reads one line without reading past it: what follows belongs to LSP.
func readLine(r io.Reader) ([]byte, error) {
	var line []byte
	var b [1]byte
	for len(line) <= maxHello {
		n, err := r.Read(b[:])
		if n == 1 {
			if b[0] == '\n' {
				return line, nil
			}
			line = append(line, b[0])
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("link: the hello is too long")
}

func writeLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// withTimeout closes c if f has not returned in time; the pipe has no
// deadlines.
func withTimeout(c io.Closer, f func() error) error {
	done := make(chan struct{})
	var expired atomic.Bool
	go func() {
		select {
		case <-done:
		case <-time.After(helloTimeout):
			expired.Store(true)
			c.Close()
		}
	}()
	err := f()
	close(done)
	if expired.Load() {
		return errors.New("link: no hello in time")
	}
	return err
}

// ServerHandshake reads the proxy's hello and answers it.
func ServerHandshake(conn io.ReadWriteCloser, server string) (ClientHello, error) {
	var hello ClientHello
	err := withTimeout(conn, func() error {
		line, err := readLine(conn)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(line, &hello); err != nil || hello.Troth != magic {
			_ = writeLine(conn, ServerHello{Troth: magic, Error: "not an editor link hello"})
			return errors.New("link: not an editor link hello")
		}
		version := 0
		for _, v := range hello.Versions {
			if slices.Contains(versions, v) && v > version {
				version = v
			}
		}
		if version == 0 {
			_ = writeLine(conn, ServerHello{Troth: magic, Error: fmt.Sprintf("this Troth speaks link version %d; update the plugin or Troth", Version)})
			return errors.New("link: no common version")
		}
		if !slices.Contains(hello.Capabilities, CapLSP) {
			_ = writeLine(conn, ServerHello{Troth: magic, Error: "the proxy does not speak LSP"})
			return errors.New("link: no common capability")
		}
		return writeLine(conn, ServerHello{Troth: magic, Version: version, Capabilities: []string{CapLSP}, Server: server})
	})
	return hello, err
}

// ClientHandshake sends the proxy's hello and reads the answer.
func ClientHandshake(conn io.ReadWriteCloser, origin lsp.Origin, client string) (ServerHello, error) {
	var answer ServerHello
	err := withTimeout(conn, func() error {
		if err := writeLine(conn, ClientHello{Troth: magic, Versions: versions, Capabilities: []string{CapLSP}, Origin: origin, Client: client}); err != nil {
			return err
		}
		line, err := readLine(conn)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(line, &answer); err != nil || answer.Troth != magic {
			return errors.New("link: the answer is not an editor link hello")
		}
		if answer.Error != "" {
			return errors.New("link: Troth refused: " + answer.Error)
		}
		if !slices.Contains(versions, answer.Version) || !slices.Contains(answer.Capabilities, CapLSP) {
			return errors.New("link: Troth chose a version or capability this proxy does not speak")
		}
		return nil
	})
	return answer, err
}
