package mssql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	mssqldrv "github.com/microsoft/go-mssqldb"

	"troth/internal/model"
)

// Failures are mapped to model.ErrorKind from positive evidence only (§2 R2):
// an engine error number, what our certificate check decided, or what the
// socket did. A cause is never inferred; anything else is ErrOther. A refused
// login passes on the server's own text with nothing added (§3.3).

// Engine error numbers that say a database or the server is not available.
var notReadyNumbers = map[int32]bool{
	913:   true, // could not find database id; may be in transition
	922:   true, // database is being recovered
	924:   true, // database is in single-user mode and already open
	926:   true, // database is marked suspect
	927:   true, // database is in the middle of a restore
	942:   true, // database is offline
	945:   true, // database cannot be opened: files inaccessible
	952:   true, // database is in transition
	955:   true, // database is in emergency mode or not accessible
	978:   true, // availability replica not readable
	983:   true, // availability replica not accessible
	4060:  true, // cannot open the database requested by the login: missing, or closed to it; says nothing about the others
	4063:  true, // cannot open the database requested by the login; the server falls back to master, and the driver refuses that login (row F3)
	18401: true, // server is in script upgrade mode
	40613: true, // database not currently available
}

// Engine error numbers that refuse a login.
var loginRefusedNumbers = map[int32]bool{
	4064:  true, // cannot open user default database
	18452: true, // login from an untrusted domain
	18456: true, // login failed
	18470: true, // account disabled
	18486: true, // account locked out
	18487: true, // password expired
	18488: true, // password must be changed
}

var lockTimeoutNumbers = map[int32]bool{1222: true}

type phase int

const (
	phaseConnect phase = iota // checking out a session, which may log in
	phaseRead                 // inside a batch on an open session
)

// classify maps a failure to a model.Error. attempt is the login made for
// this call, or nil.
//
// The result never holds the driver's error: such an error can carry the
// server's text, and with it a password, behind a harmless Error() string
// (the driver's ServerError does). Code and Message are copied instead, and
// the password is taken out of the message.
func classify(ctx context.Context, err error, during phase, attempt *loginAttempt, password string) *model.Error {
	if err == nil {
		return nil
	}
	report := reportOf(err)
	deadlinePassed := ctx.Err() != nil
	var out *model.Error
	switch {
	case during == phaseRead:
		out = classifyReadFailure(report, deadlinePassed)
	case len(report.serverErrors) > 0:
		out = classifyServerErrors(report.serverErrors)
	default:
		out = classifyLoginFailure(err, attempt, deadlinePassed)
	}
	return withoutPassword(out, password)
}

// failureReport sorts every error of one call by what it proves.
type failureReport struct {
	serverErrors  []mssqldrv.Error // in the order received, each once
	fatal         bool             // one of them ended the session
	socketFailure error            // the first one
	own           *model.Error     // this adapter's own finding, such as an invalid read
	other         error            // the first error that is none of these
}

// Errors of this severity and above end the session (SQL Server's
// documentation, "Database Engine error severities").
const fatalSeverity = 20

func reportOf(err error) failureReport {
	var report failureReport
	report.add(err)
	return report
}

func (r *failureReport) add(err error) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, part := range joined.Unwrap() {
			r.add(part)
		}
		return
	}
	var own *model.Error
	if errors.As(err, &own) {
		if r.own == nil {
			r.own = own
		}
		return
	}
	if serverErr, ok := serverError(err); ok {
		var endedSession mssqldrv.ServerError
		if errors.As(err, &endedSession) {
			r.fatal = true
		}
		all := serverErr.All
		if len(all) == 0 {
			all = []mssqldrv.Error{serverErr}
		}
		for _, part := range all {
			r.addServerError(part)
		}
		return
	}
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// classify looks at the call's own context instead: the read's is
		// also ended when the socket fails.
	case isSocketFailure(err):
		if r.socketFailure == nil {
			r.socketFailure = err
		}
	case r.other == nil:
		r.other = err
	}
}

// addServerError keeps each error once: the driver hands over a fatal error
// both as a message and as the end of the rows.
func (r *failureReport) addServerError(next mssqldrv.Error) {
	for _, known := range r.serverErrors {
		if known.Number == next.Number && known.State == next.State && known.Class == next.Class &&
			known.LineNo == next.LineNo && known.ProcName == next.ProcName && known.Message == next.Message {
			return
		}
	}
	r.serverErrors = append(r.serverErrors, next)
	if next.Class >= fatalSeverity {
		r.fatal = true
	}
}

// serverMessages is the text of every server error, in order.
func serverMessages(all []mssqldrv.Error) []string {
	messages := make([]string, 0, len(all))
	for _, e := range all {
		messages = append(messages, fmt.Sprintf("%s (error %d)", e.Message, e.Number))
	}
	return messages
}

// classifyServerErrors uses the engine error numbers. Every message the
// server sent is kept, in order.
func classifyServerErrors(all []mssqldrv.Error) *model.Error {
	out := &model.Error{Message: strings.Join(serverMessages(all), "; ")}
	firstIn := func(numbers map[int32]bool) (int32, bool) {
		for _, e := range all {
			if numbers[e.Number] {
				return e.Number, true
			}
		}
		return 0, false
	}
	if number, ok := firstIn(notReadyNumbers); ok {
		out.Kind, out.Code = model.ErrNotReady, int(number)
		return out
	}
	if number, ok := firstIn(lockTimeoutNumbers); ok {
		out.Kind, out.Code = model.ErrLockTimeout, int(number)
		out.Message = "timed out waiting for a lock: " + out.Message
		return out
	}
	if number, ok := firstIn(loginRefusedNumbers); ok {
		out.Kind, out.Code = model.ErrLoginRefused, int(number)
		return out
	}
	out.Kind, out.Code = model.ErrOther, int(all[len(all)-1].Number)
	return out
}

// classifyLoginFailure uses what the dialer, the certificate check and the
// socket recorded during the login (transport.go).
func classifyLoginFailure(err error, attempt *loginAttempt, deadlinePassed bool) *model.Error {
	if attempt == nil {
		if deadlinePassed {
			return &model.Error{Kind: model.ErrDeadline, Message: "no session became available before the deadline"}
		}
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
	}
	evidence := attempt.evidence()
	switch {
	case evidence.redirectRefusedTo != "":
		return &model.Error{Kind: model.ErrOther, Message: "the server asked to be reached at " + evidence.redirectRefusedTo + "; the adapter only connects to the address in the profile"}
	case evidence.tlsRefusal != nil:
		return &model.Error{Kind: model.ErrTLS, Message: evidence.tlsRefusal.Error(), PresentedCert: evidence.presentedCert}
	case !evidence.dialed && evidence.dialFailure != nil:
		return classifyDialFailure(evidence.dialFailure, deadlinePassed)
	case !evidence.dialed && deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "the deadline passed before a connection was attempted"}
	case !evidence.dialed:
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
	}

	// TCP was accepted. Without an engine error or a certificate refusal,
	// the login did not complete because the protocol never completed.
	if strings.Contains(err.Error(), "server does not support encryption") {
		return &model.Error{Kind: model.ErrTLS, Message: "the server answered that it does not support encryption; encryption is required"}
	}
	if strings.Contains(err.Error(), "TLS Handshake failed") && evidence.socketFailure == nil && !deadlinePassed {
		return &model.Error{Kind: model.ErrTLS, Message: "TLS handshake failed: " + strings.TrimPrefix(err.Error(), "TLS Handshake failed: "), PresentedCert: evidence.presentedCert}
	}
	return &model.Error{Kind: model.ErrEngineSilent, Message: engineSilentMessage(evidence, deadlinePassed)}
}

// engineSilentMessage says what the port did, in plain words.
func engineSilentMessage(evidence loginEvidence, deadlinePassed bool) string {
	received := evidence.bytesReceived
	switch {
	case deadlinePassed && received == 0:
		return "the port accepted the connection but sent nothing before the deadline"
	case deadlinePassed:
		return fmt.Sprintf("the port accepted the connection and sent %d bytes, but no login completed before the deadline", received)
	case evidence.socketFailure != nil && received == 0:
		return "the port accepted the connection, then closed it without sending anything (" + describeSocketFailure(evidence.socketFailure) + ")"
	case evidence.socketFailure != nil:
		return fmt.Sprintf("the port accepted the connection and sent %d bytes, then the connection ended (%s) before a login completed", received, describeSocketFailure(evidence.socketFailure))
	default:
		return fmt.Sprintf("the port accepted the connection, but what it sent (%d bytes) was not a database engine's answer", received)
	}
}

// classifyReadFailure handles a failure inside a batch on an open session.
// An error that ended the connection decides the kind, whatever else the
// batch reported before or after it; every server message is kept.
func classifyReadFailure(report failureReport, deadlinePassed bool) *model.Error {
	messages := serverMessages(report.serverErrors)
	switch {
	case report.fatal:
		out := &model.Error{Kind: model.ErrInterrupted, Message: strings.Join(append(messages, "the server ended the connection"), "; ")}
		for _, e := range report.serverErrors {
			if out.Code == 0 || e.Class >= fatalSeverity {
				out.Code = int(e.Number)
			}
			if e.Class >= fatalSeverity {
				break
			}
		}
		return out
	case report.socketFailure != nil && !deadlinePassed:
		lost := "the connection was lost during the read (" + describeSocketFailure(report.socketFailure) + ")"
		return &model.Error{Kind: model.ErrInterrupted, Message: strings.Join(append(messages, lost), "; ")}
	case len(report.serverErrors) > 0:
		return classifyServerErrors(report.serverErrors)
	case report.own != nil:
		return report.own
	case deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline"}
	case report.other != nil:
		return &model.Error{Kind: model.ErrOther, Message: report.other.Error()}
	}
	return &model.Error{Kind: model.ErrOther, Message: "the read ended without a reason from the server or the connection"}
}

// classifyDialFailure handles a TCP connection request that failed.
func classifyDialFailure(err error, deadlinePassed bool) *model.Error {
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return &model.Error{Kind: model.ErrUnreachable, Message: "the name " + dnsErr.Name + " was not found"}
	case errors.As(err, &dnsErr):
		return &model.Error{Kind: model.ErrUnreachable, Message: "the name " + dnsErr.Name + " could not be resolved"}
	case errors.Is(err, syscall.ECONNREFUSED) || isWindowsErrno(err, wsaConnRefused):
		return &model.Error{Kind: model.ErrUnreachable, Message: "connection refused"}
	case errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || isWindowsErrno(err, wsaNetUnreach) || isWindowsErrno(err, wsaHostUnreach):
		return &model.Error{Kind: model.ErrUnreachable, Message: "no route to the address"}
	case deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "no answer to the connection request before the deadline"}
	case isTimeout(err):
		return &model.Error{Kind: model.ErrUnreachable, Message: "no answer to the connection request"}
	default:
		return &model.Error{Kind: model.ErrUnreachable, Message: "connection failed: " + err.Error()}
	}
}

// serverError finds an engine error in err, by value or by pointer.
func serverError(err error) (mssqldrv.Error, bool) {
	var byValue mssqldrv.Error
	if errors.As(err, &byValue) {
		return byValue, true
	}
	var byPointer *mssqldrv.Error
	if errors.As(err, &byPointer) && byPointer != nil {
		return *byPointer, true
	}
	return mssqldrv.Error{}, false
}

// Windows socket error numbers, which syscall does not map to the Unix
// names on that platform.
const (
	wsaConnAborted = 10053
	wsaConnReset   = 10054
	wsaNetUnreach  = 10051
	wsaConnRefused = 10061
	wsaHostUnreach = 10065
)

func isWindowsErrno(err error, number uintptr) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && uintptr(errno) == number
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() || errors.Is(err, os.ErrDeadlineExceeded)
}

func isSocketFailure(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return true
	}
	text := err.Error()
	for _, phrase := range []string{"connection reset", "broken pipe", "forcibly closed", "use of closed network connection", "bad connection"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// describeSocketFailure says what the socket did, in plain words.
func describeSocketFailure(err error) string {
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "closed by the other side"
	case errors.Is(err, net.ErrClosed):
		return "closed locally"
	case errors.Is(err, syscall.ECONNRESET) || isWindowsErrno(err, wsaConnReset) || strings.Contains(err.Error(), "reset"):
		return "reset by the other side"
	case isTimeout(err):
		return "timed out"
	case isWindowsErrno(err, wsaConnAborted) || strings.Contains(err.Error(), "aborted"):
		return "aborted by the local system"
	}
	return "socket error: " + err.Error()
}

// withoutPassword returns a copy of e with the password taken out of the
// message and no wrapped error. No connection string is ever built with the
// password in it (session.go driverConfig), so what this removes is text the
// server itself sent back.
func withoutPassword(e *model.Error, password string) *model.Error {
	message := e.Message
	if password != "" {
		message = strings.ReplaceAll(message, password, "[password removed]")
	}
	return &model.Error{Kind: e.Kind, Code: e.Code, Message: message, Blocker: e.Blocker, PresentedCert: e.PresentedCert}
}

// invalidRead reports a read whose shape cannot be trusted; it is never
// shown as structure (§2 R6).
func invalidRead(format string, args ...any) *model.Error {
	return &model.Error{Kind: model.ErrInvalidRead, Message: fmt.Sprintf(format, args...)}
}
