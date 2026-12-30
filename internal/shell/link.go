package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"troth/internal/api"
)

// The program and its window are two processes. They talk over the window
// process's own standard input and output, which nobody else can open. Both
// sides ask and answer: the window passes on what its page asks, and the
// program asks for a file dialog or for the window to close.
//
// Each message is one JSON value. A question has a name and a number, and its
// answer carries the same number. Several can be under way at once, so a wait
// for events holds up nothing else.

type linkMessage struct {
	ID uint64 `json:"id"`
	// Ask names what is asked. Without it, the message is an answer, or takes a
	// question back.
	Ask    string          `json:"ask,omitempty"`
	Cancel bool            `json:"cancel,omitempty"`
	Value  json.RawMessage `json:"value,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// answerer answers one kind of question.
type answerer func(ctx context.Context, value json.RawMessage) (any, error)

// errLinkEnded is the answer to every question once the other process is gone.
var errLinkEnded = errors.New("the other part of Troth has ended")

type link struct {
	answers map[string]answerer
	ended   chan struct{} // closed by end

	mu      sync.Mutex
	unsent  []linkMessage
	hasMail chan struct{} // holds one signal while unsent may have something
	last    uint64
	waiting map[uint64]chan linkMessage   // our questions
	running map[uint64]context.CancelFunc // the other side's questions
	isEnded bool
	atWork  sync.WaitGroup // the other side's questions that are being answered
}

func newLink(out io.Writer, answers map[string]answerer) *link {
	l := &link{
		answers: answers,
		ended:   make(chan struct{}),
		hasMail: make(chan struct{}, 1),
		waiting: map[uint64]chan linkMessage{},
		running: map[uint64]context.CancelFunc{},
	}
	go l.write(out)
	return l
}

// write sends messages in their order until the link ends. It alone waits when
// the other side does not read; what waits for an answer can still give up.
func (l *link) write(out io.Writer) {
	for encoder := json.NewEncoder(out); ; {
		select {
		case <-l.ended:
			return
		case <-l.hasMail:
		}
		l.mu.Lock()
		messages := l.unsent
		l.unsent = nil
		l.mu.Unlock()
		for _, message := range messages {
			if err := encoder.Encode(message); err != nil {
				l.end() // nobody reads any more
				return
			}
		}
	}
}

// listen takes messages until the other side is gone, and then ends the link.
func (l *link) listen(in io.Reader) {
	defer l.end()
	for decoder := json.NewDecoder(in); ; {
		var message linkMessage
		if err := decoder.Decode(&message); err != nil {
			return
		}
		switch {
		case message.Ask != "":
			l.answer(message)
		case message.Cancel:
			l.mu.Lock()
			cancel := l.running[message.ID]
			l.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		default:
			l.mu.Lock()
			waiting := l.waiting[message.ID]
			delete(l.waiting, message.ID)
			l.mu.Unlock()
			if waiting != nil {
				waiting <- message
			}
		}
	}
}

// answer works on a question beside the others and sends what comes of it.
func (l *link) answer(question linkMessage) {
	ctx, cancel := context.WithCancel(context.Background())
	l.mu.Lock()
	if l.isEnded {
		l.mu.Unlock()
		cancel()
		return
	}
	l.running[question.ID] = cancel
	l.atWork.Add(1)
	l.mu.Unlock()
	go func() {
		defer l.atWork.Done()
		defer func() {
			l.mu.Lock()
			delete(l.running, question.ID)
			l.mu.Unlock()
			cancel()
		}()
		l.send(l.answerTo(ctx, question))
	}()
}

func (l *link) answerTo(ctx context.Context, question linkMessage) (reply linkMessage) {
	failed := func(reason string) linkMessage { return linkMessage{ID: question.ID, Error: reason} }
	defer func() {
		if recover() != nil { // one failed question must not end the process
			reply = failed("internal error in " + question.Ask)
		}
	}()
	answer, known := l.answers[question.Ask]
	if !known {
		return failed("there is no answer to " + question.Ask)
	}
	value, err := answer(ctx, question.Value)
	if err != nil {
		return failed(err.Error())
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return failed(err.Error())
	}
	return linkMessage{ID: question.ID, Value: raw}
}

// ask sends a question and waits for its answer, which it returns as it came.
func (l *link) ask(ctx context.Context, what string, value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	answered := make(chan linkMessage, 1)
	l.mu.Lock()
	if l.isEnded {
		l.mu.Unlock()
		return nil, errLinkEnded
	}
	l.last++
	id := l.last
	l.waiting[id] = answered
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, id)
		l.mu.Unlock()
	}()
	l.send(linkMessage{ID: id, Ask: what, Value: raw})
	select {
	case reply := <-answered:
		if reply.Error != "" {
			return nil, errors.New(reply.Error)
		}
		return reply.Value, nil
	case <-ctx.Done():
		l.send(linkMessage{ID: id, Cancel: true})
		return nil, ctx.Err()
	case <-l.ended:
		return nil, errLinkEnded
	}
}

// send puts a message in the queue of write.
func (l *link) send(message linkMessage) {
	l.mu.Lock()
	l.unsent = append(l.unsent, message)
	l.mu.Unlock()
	select {
	case l.hasMail <- struct{}{}:
	default: // write has not looked since the last signal
	}
}

// end gives up every question in both directions. It can be called again.
func (l *link) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.isEnded {
		return
	}
	l.isEnded = true
	close(l.ended)
	for _, cancel := range l.running {
		cancel()
	}
}

func (l *link) hasEnded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.isEnded
}

// The questions. The window's process asks the first group, the program the
// second.
const (
	askInvoke   = "invoke"   // a page's call; invokeQuestion, answered with a Reply
	askEvents   = "events"   // a page's wait for events; its number, answered with an EventBatch
	askMayClose = "mayClose" // whether the window may close now; answered with a bool
	askQuit     = "quit"     // the user wants to end Troth, not only the window

	askComeForward = "comeForward"
	askClose       = "close"      // close the window, after asking askMayClose
	askSaveDialog  = "saveDialog" // saveQuestion, answered with the path, or "" when cancelled
	askOpenDialog  = "openDialog" // the folder to start in, answered likewise
)

type invokeQuestion struct {
	Method string          `json:"method"`
	Args   json.RawMessage `json:"args"`
}

type saveQuestion struct {
	Name   string           `json:"name"`
	Format api.ExportFormat `json:"format"`
}
