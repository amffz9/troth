package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Message is one JSON-RPC 2.0 message: a request (Method and ID), a
// notification (Method only) or a response (ID and Result or Error).
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
}

func (m Message) IsRequest() bool      { return m.Method != "" && len(m.ID) > 0 }
func (m Message) IsNotification() bool { return m.Method != "" && len(m.ID) == 0 }
func (m Message) IsResponse() bool     { return m.Method == "" && len(m.ID) > 0 }

// ResponseError is the error of a response.
type ResponseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *ResponseError) Error() string { return fmt.Sprintf("%d: %s", e.Code, e.Message) }

// Error codes of JSON-RPC and LSP, and Troth's own.
const (
	CodeParseError       = -32700
	CodeInvalidRequest   = -32600
	CodeMethodNotFound   = -32601
	CodeInvalidParams    = -32602
	CodeInternalError    = -32603
	CodeNotInitialized   = -32002
	CodeRequestCancelled = -32800
	CodeContentModified  = -32801
	CodeRequestFailed    = -32803
	// CodeNotRunning is answered by the proxy while Troth is not running.
	CodeNotRunning = -32901
	// CodeRefused is answered when Troth will not give what was asked, for
	// example an object of a database the folder is not bound to.
	CodeRefused = -32902
)

// maxMessage limits one message. A PHP file of this size is not edited by hand.
const maxMessage = 32 << 20

// A header line is at most maxHeaderLine bytes, and a message has at most
// maxHeaders of them, so that headers alone cannot fill memory.
const (
	maxHeaderLine = 1024
	maxHeaders    = 16
)

var errHeader = errors.New("lsp: malformed message header")

// Reader reads framed messages: headers, a blank line, then Content-Length
// bytes of JSON.
type Reader struct{ r *bufio.Reader }

func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 64<<10)} }

// Read returns the next message and its body exactly as it was sent.
func (r *Reader) Read() (Message, []byte, error) {
	length := -1
	for n := 0; ; n++ {
		if n > maxHeaders {
			return Message{}, nil, errHeader
		}
		// ReadSlice stops at the buffer's size, which bounds the line.
		raw, err := r.r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) || len(raw) > maxHeaderLine {
			return Message{}, nil, errHeader
		}
		if err != nil {
			if err == io.EOF && len(raw) == 0 && length < 0 && n == 0 {
				return Message{}, nil, io.EOF
			}
			if err == io.EOF {
				return Message{}, nil, io.ErrUnexpectedEOF
			}
			return Message{}, nil, err
		}
		line := strings.TrimRight(string(raw), "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return Message{}, nil, errHeader
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 {
				return Message{}, nil, errHeader
			}
			length = n
		}
	}
	if length < 0 {
		return Message{}, nil, errHeader
	}
	if length > maxMessage {
		return Message{}, nil, fmt.Errorf("lsp: a message of %d bytes is too large", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r.r, body); err != nil {
		return Message{}, nil, err
	}
	var msg Message
	if err := json.Unmarshal(body, &msg); err != nil {
		return Message{}, body, fmt.Errorf("lsp: a message is not valid JSON (%T)", err)
	}
	return msg, body, nil
}

// Writer writes framed messages. It is safe for concurrent use.
type Writer struct {
	mu sync.Mutex
	w  io.Writer
}

func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

// WriteRaw writes a body that is already JSON.
func (w *Writer) WriteRaw(body []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(body))
	buf.Write(body)
	_, err := w.w.Write(buf.Bytes())
	return err
}

// Write writes one message.
func (w *Writer) Write(msg Message) error {
	msg.JSONRPC = "2.0"
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return w.WriteRaw(body)
}

// Reply answers a request with a result; nil becomes null.
func (w *Writer) Reply(id json.RawMessage, result any) error {
	raw, err := marshalResult(result)
	if err != nil {
		return w.ReplyError(id, CodeInternalError, "the answer could not be encoded")
	}
	return w.Write(Message{ID: id, Result: raw})
}

// ReplyError answers a request with an error.
func (w *Writer) ReplyError(id json.RawMessage, code int, message string) error {
	return w.Write(Message{ID: id, Error: &ResponseError{Code: code, Message: message}})
}

// Notify sends a notification.
func (w *Writer) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return w.Write(Message{Method: method, Params: raw})
}

// Request sends a request with the given id.
func (w *Writer) Request(id string, method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	rawID, _ := json.Marshal(id)
	return w.Write(Message{ID: rawID, Method: method, Params: raw})
}

func marshalResult(result any) (json.RawMessage, error) {
	if result == nil {
		return json.RawMessage("null"), nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	return raw, nil
}

// IDString returns a request id as text, for maps.
func IDString(id json.RawMessage) string { return string(bytes.TrimSpace(id)) }
