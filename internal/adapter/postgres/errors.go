package postgres

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"

	"troth/internal/model"
)

// Failures are mapped to model.ErrorKind from positive evidence only (§2 R2):
// a SQLSTATE the server sent, what our certificate check decided, or what the
// socket did. A cause is never inferred; anything else is ErrOther.
//
// model.Error.Code is a number and a SQLSTATE is five characters, so Code
// stays 0 and the SQLSTATE is model.Error.State. It also goes into the
// message, and into Err as a sqlState, which carries the code and nothing of
// the server's text.

// sqlState is the SQLSTATE of a server error, kept in model.Error.Err so that
// the adapter (and its tests) can tell errors apart without parsing text.
type sqlState string

func (s sqlState) Error() string { return "SQLSTATE " + string(s) }

// stateOf returns the SQLSTATE carried by err, or "".
func stateOf(err error) string {
	var state sqlState
	if errors.As(err, &state) {
		return string(state)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

type phase int

const (
	phaseConnect phase = iota // logging in
	phaseRead                 // a statement on an open session
)

// classify maps a failure to a model.Error. attempt is the login made for
// this call, or nil. The result never holds the driver's error, which can
// carry the server's text and with it a password; the password is taken out
// of the message as well.
func classify(ctx context.Context, err error, during phase, attempt *loginAttempt, password string) *model.Error {
	if err == nil {
		return nil
	}
	var own *model.Error
	if errors.As(err, &own) && own.Kind != "" {
		return withoutPassword(own, password)
	}
	deadlinePassed := ctx.Err() != nil
	var out *model.Error
	var pgErr *pgconn.PgError
	switch {
	case during == phaseConnect && attempt != nil && attempt.evidence().tlsRefusal != nil:
		// Our own certificate check refused: nothing else was sent.
		out = classifyLoginFailure(err, attempt, deadlinePassed)
	case errors.As(err, &pgErr):
		out = classifyServerError(pgErr, during, deadlinePassed)
	case during == phaseConnect:
		out = classifyLoginFailure(err, attempt, deadlinePassed)
	default:
		out = classifyReadFailure(err, deadlinePassed)
	}
	return withoutPassword(out, password)
}

// classifyServerError uses the SQLSTATE (PostgreSQL documentation, appendix
// "PostgreSQL Error Codes"). The message keeps the server's text with its
// detail, which may be shown but never logged.
func classifyServerError(e *pgconn.PgError, during phase, deadlinePassed bool) *model.Error {
	out := &model.Error{Kind: model.ErrOther, State: e.Code, Message: serverText(e), Err: sqlState(e.Code)}
	class := e.Code
	if len(class) >= 2 {
		class = class[:2]
	}
	fatal := strings.EqualFold(e.SeverityUnlocalized, "FATAL") || strings.EqualFold(e.SeverityUnlocalized, "PANIC") ||
		(e.SeverityUnlocalized == "" && (strings.EqualFold(e.Severity, "FATAL") || strings.EqualFold(e.Severity, "PANIC")))
	switch {
	case class == "28":
		// 28000 invalid_authorization_specification (pg_hba.conf, or no such
		// role), 28P01 invalid_password.
		out.Kind = model.ErrLoginRefused
	case e.Code == "3D000" || e.Code == "57P03":
		// 3D000: the database does not exist; 57P03: the server is starting,
		// stopping or in recovery and lets nobody in.
		out.Kind = model.ErrNotReady
	case during == phaseConnect && e.Code == "55000":
		// At login, object_not_in_prerequisite_state is "database is not
		// currently accepting connections" (ALTER DATABASE ... ALLOW_CONNECTIONS false).
		out.Kind = model.ErrNotReady
	case during == phaseConnect && e.Code == "42501":
		// At login, insufficient_privilege is a missing CONNECT right on this
		// one database. Like SQL Server's error 4060, it says nothing about the
		// others, so it is filed with the database, not the login.
		out.Kind = model.ErrNotReady
	case e.Code == "55P03":
		// lock_not_available: lock_timeout raises this code (and NOWAIT).
		out.Kind = model.ErrLockTimeout
		out.Message = "timed out waiting for a lock: " + out.Message
	case e.Code == "57014":
		// query_canceled: our statement_timeout, or the cancel request sent
		// when the call's context ended. lock_timeout never raises it.
		out.Kind = model.ErrDeadline
	case class == "08" || class == "57" && fatal:
		// connection_exception; admin_shutdown and crash_shutdown end the session.
		out.Kind = model.ErrInterrupted
	case fatal && during == phaseRead:
		out.Kind = model.ErrInterrupted
	}
	return out
}

// serverText is the server's message with its SQLSTATE and detail.
func serverText(e *pgconn.PgError) string {
	text := e.Message
	if e.Detail != "" {
		text += " (" + e.Detail + ")"
	}
	return text + " (SQLSTATE " + e.Code + ")"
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
		return &model.Error{Kind: model.ErrOther, Message: "the driver was asked to connect to " + evidence.redirectRefusedTo + "; the adapter only connects to the address in the profile"}
	case evidence.tlsRefusal != nil:
		return &model.Error{Kind: model.ErrTLS, Message: evidence.tlsRefusal.Error(), PresentedCert: evidence.presentedCert}
	case !evidence.dialed && evidence.dialFailure != nil:
		return classifyDialFailure(evidence.dialFailure, deadlinePassed)
	case !evidence.dialed && deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "the deadline passed before a connection was attempted"}
	case !evidence.dialed:
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
	}

	// TCP was accepted. Without a server error or a certificate refusal, the
	// login did not complete because the protocol never completed.
	if evidence.answeredTLSRequest == 'N' && evidence.tlsRequested {
		return &model.Error{Kind: model.ErrTLS, Message: "the server answered that it does not offer TLS; the profile's TLS policy requires it"}
	}
	if !evidence.tlsRequested && strings.Contains(err.Error(), "authentication method requirement") {
		// pgconn refused the server's request under plainRequireAuth.
		return &model.Error{Kind: model.ErrTLS, Message: "the server does not offer TLS and asked for the password in clear text or as an MD5 hash; without TLS the adapter does not send it"}
	}
	var handshake tls.AlertError
	var recordHeader tls.RecordHeaderError
	tlsFailed := errors.As(err, &handshake) || errors.As(err, &recordHeader)
	if evidence.answeredTLSRequest == 'S' && tlsFailed && evidence.socketFailure == nil && !deadlinePassed {
		return &model.Error{Kind: model.ErrTLS, Message: "the TLS handshake failed: " + handshakeText(err), PresentedCert: evidence.presentedCert}
	}
	return &model.Error{Kind: model.ErrEngineSilent, Message: engineSilentMessage(evidence, deadlinePassed)}
}

// handshakeText is the TLS library's own words, without the driver's prefix
// (which names the login and database).
func handshakeText(err error) string {
	var handshake tls.AlertError
	if errors.As(err, &handshake) {
		return handshake.Error()
	}
	var recordHeader tls.RecordHeaderError
	if errors.As(err, &recordHeader) {
		return recordHeader.Msg
	}
	return "unknown"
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
		return fmt.Sprintf("the port accepted the connection, but what it sent (%d bytes) was not a PostgreSQL server's answer", received)
	}
}

// classifyReadFailure handles a failure on an open session that carries no
// server error.
func classifyReadFailure(err error, deadlinePassed bool) *model.Error {
	switch {
	case deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "the call did not finish before its deadline"}
	case isSocketFailure(err):
		return &model.Error{Kind: model.ErrInterrupted, Message: "the connection was lost during the read (" + describeSocketFailure(err) + ")"}
	case pgconn.SafeToRetry(err) || strings.Contains(err.Error(), "conn closed"):
		return &model.Error{Kind: model.ErrInterrupted, Message: "the session had already ended"}
	}
	return &model.Error{Kind: model.ErrOther, Message: err.Error()}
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

// Windows socket error numbers, which syscall does not map to the Unix names
// on that platform.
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
	return errors.As(err, &errno)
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
// message. The only wrapped error kept is a sqlState, which holds no text.
func withoutPassword(e *model.Error, password string) *model.Error {
	message := e.Message
	if password != "" {
		message = strings.ReplaceAll(message, password, "[password removed]")
	}
	var kept error
	if state := stateOf(e.Err); state != "" {
		kept = sqlState(state)
	}
	return &model.Error{Kind: e.Kind, Code: e.Code, State: e.State, Message: message, Blocker: e.Blocker, PresentedCert: e.PresentedCert, Err: kept}
}

// invalidRead reports a read whose shape cannot be trusted; it is never
// shown as structure (§2 R6).
func invalidRead(format string, args ...any) *model.Error {
	return &model.Error{Kind: model.ErrInvalidRead, Message: fmt.Sprintf(format, args...)}
}

var errConnectionClosed = &model.Error{Kind: model.ErrOther, Message: "the connection is closed"}
