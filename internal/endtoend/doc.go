// Package endtoend tests the real core joined to the real SQL Server adapter,
// against throwaway containers. It holds the rows of design section 9 that
// neither half can prove alone: a restarted tool, a server swapped behind an
// unchanged address, and what the user is shown afterwards.
//
// The tests run only with TROTH_LIVE=1 and need Docker. They start and remove
// their own containers through internal/testkit and touch no others.
//
// Reading order: tool_test.go (one running copy of Troth), servers_test.go
// (its servers), then identity_test.go and reading_test.go (the rows).
package endtoend
