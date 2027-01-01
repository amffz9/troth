// Package fakecore is a made-up implementation of api.Core, used by
// `troth --demo`, by the window's browser tests and by the screenshots. It
// covers every state of design §6 with invented data, including hostile names
// (row X2). It never opens a connection or touches a file.
//
// The fake decides the way the real core is meant to: the decision table of
// §6.2 and the marks of §6.3 are copied in rules.go so that the window can be
// tested against every answer. Where the fake and the real core disagree, the
// real core is right.
//
// Reading order:
//
//   - fake.go: the Fake type and its state.
//   - rules.go: decisions, marks and counts.
//   - connections.go, accept.go, names.go, objects.go, search.go,
//     details.go: the api.Core methods, one subject per file.
//   - loaddetails.go: reading every detail of a database at once.
//   - queries.go, answers.go: query tabs, on sessions without a server, and
//     the rows they get.
//   - dataset.go: the made-up connections and what each one shows.
//   - builders.go, ddl.go, hostile.go: helpers for the data set.
//   - listed.go: constraints, triggers and schemas, listed as a server does.
//   - fake_test.go: every state is present, the staging walk-through, and
//     what is refused, with the reasons.
package fakecore
