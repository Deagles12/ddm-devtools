package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Profile the end-to-end Go declaration workload, including the additional
// semantic structures built eagerly by the reference engine.
func BenchmarkDeclarationWorkload(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 1200; i++ {
		source := ""
		for j := 0; j < 10; j++ {
			id := 10*i + j
			source += fmt.Sprintf("class Probe%05d : Base { void Scan%05d(int x) { Run(x); } bool Ready() { return true; } }\n", id, id)
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%04d.c", i)), []byte(source), 0600); err != nil {
			b.Fatal(err)
		}
	}
	e, err := newEngine([]string{root})
	if err != nil {
		b.Fatal(err)
	}
	b.Run("rebuild", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			e.refresh(true)
		}
	})
	e.ensureIndex()
	if e.classCount != 12000 {
		b.Fatal(e.classCount)
	}
	b.Run("substring", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := e.find("be09", 5, false, "", false); err != nil {
				b.Fatal(err)
			}
		}
	})
}
