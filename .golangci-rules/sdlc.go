// sdlc.go — sdlc's own ruleguard rules, for defect kinds its review escapes
// showed. Unlike bugclasses.go and modern.go, which are copies of ferret's
// pack, this file is sdlc's: edit it here. Like them it is DSL, not a program.
package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

//doc:summary regexp.MustCompile on a pattern built at run time
//doc:before  regexp.MustCompile(regexp.QuoteMeta(v) + `$`)
//doc:after   re, err := regexp.Compile(regexp.QuoteMeta(v) + `$`); if err != nil { ... }
//doc:tags    correctness
func mustCompileData(m dsl.Matcher) {
	// #900 built a pattern from a diff's line and MustCompile panicked on one
	// that was not UTF-8 (#923). A constant pattern cannot fail at run time.
	m.Match(`regexp.MustCompile($p)`, `regexp.MustCompilePOSIX($p)`).
		Where(!m["p"].Const && !m.File().Name.Matches(`_test\.go$`)).
		Report(`mustCompileData: a pattern built from data can fail to compile; use regexp.Compile and handle its error`)
}
