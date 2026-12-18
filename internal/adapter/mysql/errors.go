package mysql

import (
	"context"
	"crypto/tls"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	mysqldrv "github.com/go-sql-driver/mysql"

	"troth/internal/model"
)

// Failures are mapped to model.ErrorKind from positive evidence only (§2 R2):
// a server error number, what our certificate check decided, what the
// driver found in the server's greeting, or what the socket did. A cause is
// never inferred; anything else is ErrOther. A refused login passes on the
// server's own text, with plainRefusalNote added only when the connection had
// no TLS.

// Server error numbers that refuse a login.
var loginRefusedNumbers = map[uint16]bool{
	1045: true, // access denied for the user (wrong password, unknown user)
	1698: true, // access denied for the user (its authentication plugin refused it)
	1130: true, // the host may not connect to this server
	1862: true, // the password has expired
	3118: true, // MySQL: the account is locked
	4151: true, // MariaDB: the account is locked
}

// Server error numbers that say a database or object does not exist, or is
// not visible to this login: the server does not tell the two apart.
var notFoundNumbers = map[uint16]bool{
	1044: true, // access denied to the database
	1049: true, // unknown database
	1142: true, // command denied for the table
	1143: true, // command denied for the column
	1146: true, // the table does not exist
	1305: true, // the routine does not exist
	1360: true, // the trigger does not exist
}

// Waits for a lock (innodb_lock_wait_timeout and lock_wait_timeout both end
// with 1205).
var lockTimeoutNumbers = map[uint16]bool{1205: true}

// A statement ran into the server's own time limit.
var deadlineNumbers = map[uint16]bool{
	3024: true, // MySQL: max_execution_time exceeded
	1969: true, // MariaDB: max_statement_time exceeded
}

// The server ended the statement or the session.
var interruptedNumbers = map[uint16]bool{
	1053: true, // the server is shutting down
	1317: true, // the statement was interrupted (KILL QUERY)
	1927: true, // MariaDB: the connection was killed
	4031: true, // MySQL: the session was ended for inactivity
}

type phase int

const (
	phaseConnect phase = iota // checking out a session, which may log in
	phaseRead                 // inside a call on an open session
)

// classify maps a failure to a model.Error. attempt is the login made for
// this call, or nil.
//
// The result never holds the driver's error, whose text can carry the
// server's message, and with it perhaps a password. Code and Message are
// copied instead, and the password is taken out of the message.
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
		if out.Kind == model.ErrLoginRefused && attempt != nil && attempt.evidence().dialed && !attempt.evidence().tlsChecked {
			out.Message += "; " + plainRefusalNote
		}
	default:
		out = classifyLoginFailure(report, err, attempt, deadlinePassed)
	}
	return withoutPassword(out, password)
}

// plainRefusalNote follows a refused login without TLS, which may be the
// adapter's own doing (plainkey.go).
const plainRefusalNote = "the connection has no TLS, and without it Troth does not send the password where someone posing as the server could read it, which caching_sha2_password (when the server's cache misses) and sha256_password need"

// failureReport sorts every error of one call by what it proves.
type failureReport struct {
	serverErrors  []mysqldrv.MySQLError // in the order received
	lostSession   bool                  // the driver says the session is gone
	noTLS         bool                  // the server's greeting offered no TLS
	plainPassword bool                  // the server asked for a password plugin that is off
	socketFailure error
	own           *model.Error // this adapter's own finding, such as an invalid read
	other         error        // the first error that is none of these
}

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
	var serverErr *mysqldrv.MySQLError
	if errors.As(err, &serverErr) && serverErr != nil {
		r.serverErrors = append(r.serverErrors, *serverErr)
		// SQLSTATE class 08 is a connection exception: the server closes the
		// session after it, and so does the driver.
		if serverErr.SQLState[0] == '0' && serverErr.SQLState[1] == '8' && serverErr.Number != 1047 {
			r.lostSession = true
		}
		return
	}
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// classify looks at the call's own context instead: the work's is
		// also ended when the socket fails.
	case errors.Is(err, mysqldrv.ErrNoTLS):
		r.noTLS = true
	case errors.Is(err, mysqldrv.ErrCleartextPassword) || errors.Is(err, mysqldrv.ErrOldPassword):
		r.plainPassword = true
	case errors.Is(err, mysqldrv.ErrInvalidConn) || errors.Is(err, driver.ErrBadConn):
		r.lostSession = true
	case isSocketFailure(err):
		if r.socketFailure == nil {
			r.socketFailure = err
		}
	case r.other == nil:
		r.other = err
	}
}

// serverMessages is the text of every server error, in order.
func serverMessages(all []mysqldrv.MySQLError) []string {
	messages := make([]string, 0, len(all))
	for _, e := range all {
		messages = append(messages, fmt.Sprintf("%s (error %d)", e.Message, e.Number))
	}
	return messages
}

// classifyServerErrors uses the server's error numbers. Every message the
// server sent is kept, in order.
func classifyServerErrors(all []mysqldrv.MySQLError) *model.Error {
	out := &model.Error{Message: strings.Join(serverMessages(all), "; ")}
	firstIn := func(numbers map[uint16]bool) (uint16, bool) {
		for _, e := range all {
			if numbers[e.Number] {
				return e.Number, true
			}
		}
		return 0, false
	}
	if number, ok := firstIn(lockTimeoutNumbers); ok {
		out.Kind, out.Code = model.ErrLockTimeout, int(number)
		out.Message = "timed out waiting for a lock: " + out.Message
		return out
	}
	if number, ok := firstIn(deadlineNumbers); ok {
		out.Kind, out.Code = model.ErrDeadline, int(number)
		return out
	}
	if number, ok := firstIn(loginRefusedNumbers); ok {
		out.Kind, out.Code = model.ErrLoginRefused, int(number)
		return out
	}
	if number, ok := firstIn(notFoundNumbers); ok {
		out.Kind, out.Code = model.ErrNotFound, int(number)
		return out
	}
	if number, ok := firstIn(interruptedNumbers); ok {
		out.Kind, out.Code = model.ErrInterrupted, int(number)
		return out
	}
	out.Kind, out.Code = model.ErrOther, int(all[len(all)-1].Number)
	return out
}

// classifyLoginFailure uses what the driver found in the server's greeting,
// what the dial function and the certificate check recorded during the login
// (transport.go), and what the socket did.
func classifyLoginFailure(report failureReport, err error, attempt *loginAttempt, deadlinePassed bool) *model.Error {
	if report.noTLS {
		return &model.Error{Kind: model.ErrTLS, Message: "the server does not offer TLS, and the profile's TLS policy requires it; nothing of the login was sent"}
	}
	if report.plainPassword {
		return &model.Error{Kind: model.ErrOther, Message: "the server asked for the password in clear text or in the old insecure form; the adapter never sends it that way"}
	}
	if attempt == nil {
		if deadlinePassed {
			return &model.Error{Kind: model.ErrDeadline, Message: "no session became available before the deadline"}
		}
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
	}
	evidence := attempt.evidence()
	switch {
	case evidence.tlsRefusal != nil:
		return &model.Error{Kind: model.ErrTLS, Message: evidence.tlsRefusal.Error(), PresentedCert: evidence.presentedCert}
	case !evidence.dialed && evidence.dialFailure != nil:
		return classifyDialFailure(evidence.dialFailure, deadlinePassed)
	case !evidence.dialed && deadlinePassed:
		return &model.Error{Kind: model.ErrDeadline, Message: "the deadline passed before a connection was attempted"}
	case !evidence.dialed:
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
	}
	// TCP was accepted. A TLS handshake that failed for another reason than
	// our check: the greeting was a MySQL server's (the driver asks for TLS
	// only after reading one), so this is about encryption.
	if isTLSFailure(err) && evidence.socketFailure == nil && !deadlinePassed {
		return &model.Error{Kind: model.ErrTLS, Message: "TLS handshake failed: " + err.Error(), PresentedCert: evidence.presentedCert}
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
		return fmt.Sprintf("the port accepted the connection, but what it sent (%d bytes) was not a MySQL or MariaDB server's answer", received)
	}
}

// classifyReadFailure handles a failure on an open session. A failure that
// ended the session decides the kind, whatever else was reported; every
// server message is kept.
func classifyReadFailure(report failureReport, deadlinePassed bool) *model.Error {
	messages := serverMessages(report.serverErrors)
	switch {
	case report.lostSession && !deadlinePassed:
		out := &model.Error{Kind: model.ErrInterrupted, Message: strings.Join(append(messages, "the session ended"), "; ")}
		if len(report.serverErrors) > 0 {
			out.Code = int(report.serverErrors[0].Number)
		}
		return out
	case report.socketFailure != nil && !deadlinePassed:
		lost := "the connection was lost (" + describeSocketFailure(report.socketFailure) + ")"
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
	return &model.Error{Kind: model.ErrOther, Message: "the call ended without a reason from the server or the connection"}
}

// classifyDialFailure handles a TCP connection request that failed.
func classifyDialFailure(err error, deadlinePassed bool) *model.Error {
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, errOtherAddress):
		return &model.Error{Kind: model.ErrOther, Message: err.Error()}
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

// isTLSFailure recognises an error of the TLS handshake itself.
func isTLSFailure(err error) bool {
	var alert tls.AlertError
	var header tls.RecordHeaderError
	if errors.As(err, &alert) || errors.As(err, &header) {
		return true
	}
	return strings.HasPrefix(err.Error(), "tls: ") || strings.Contains(err.Error(), "remote error: tls")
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
	for _, phrase := range []string{"connection reset", "broken pipe", "forcibly closed", "use of closed network connection"} {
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

// callErrors is every error of one call, in the order they came. Its text may
// contain anything the server sent: it goes to classify and no further.
type callErrors []error

func (c callErrors) Error() string   { return errors.Join(c...).Error() }
func (c callErrors) Unwrap() []error { return c }

// withoutPassword returns a copy of e with the password taken out of the
// message and no wrapped error.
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
