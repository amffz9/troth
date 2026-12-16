// Package testkit supports the live tests of the database adapters.
//
// It starts SQL Server containers, gives an admin connection to use as the
// oracle (the source of truth a test compares the adapter with), provides a
// TCP proxy that misbehaves on request, and issues throwaway certificates.
// Containers are named troth-test-*, labelled troth.test=1 and with this
// process's RunID, and bound to 127.0.0.1 only. Every method acts on the id
// docker gave at creation and refuses a handle this run did not create.
// RemoveRun removes only this run's containers; RemoveStale, called
// explicitly, removes other runs' containers older than a stated age.
// Docker errors never echo their arguments, which carry generated passwords.
//
// Files, in reading order:
//
//	docker.go  containers: Start, Replace, Restart, Stop, Pause, Remove,
//	           RemoveRun, RemoveStale, Admin, WaitReady
//	proxy.go   the TCP proxy and its modes (pass, refuse, stall, reset, garbage)
//	certs.go   a test certificate authority and leaf certificates
package testkit
