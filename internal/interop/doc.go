// Package interop holds tests that run minigit and the real git side by
// side on the same inputs and compare the results. Real git is only a
// test oracle; minigit never calls it. The tests skip themselves when git
// is not installed.
package interop
