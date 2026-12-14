package main

import (
	"context"
	"fmt"
	"testing"
)

func TestCompactOperators(t *testing.T) {
	s, err := compactResult("a < b && b > c")
	if err != nil || s != `"a < b && b > c"` {
		t.Fatalf("%s %v", s, err)
	}
}

func BenchmarkSharedPrefix(b *testing.B) {
	names := make([]string, 10000)
	for i := range names {
		names[i] = fmt.Sprintf("generatedsymbol%05d", i)
	}
	b.Run("build", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var l symbolLexicon
			for _, s := range names {
				l.sync(s, true)
			}
		}
	})
	var l symbolLexicon
	for _, s := range names {
		l.sync(s, true)
	}
	b.Run("lookup", func(b *testing.B) {
		q := "generatedsymbol09999"
		for i := 0; i < b.N; i++ {
			l.visitCandidates(context.Background(), q, func(n string) { rankSymbol(q, n) })
		}
	})
}
