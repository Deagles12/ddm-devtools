package main

import (
	"context"
	"strings"
)

// Lexicon is an auxiliary index of distinct lowercase symbol names.
// It is protected by Engine.mu; only the index writer changes postings.
type symbolLexicon struct {
	names   map[string]bool
	grams   map[string]map[string]bool
	lengths map[int]map[string]bool
}

func (l *symbolLexicon) sync(name string, present bool) {
	if l.names[name] == present {
		return
	}
	if l.names == nil {
		l.names = map[string]bool{}
		l.grams = map[string]map[string]bool{}
		l.lengths = map[int]map[string]bool{}
	}
	if present {
		l.names[name] = true
		if l.lengths[len(name)] == nil {
			l.lengths[len(name)] = map[string]bool{}
		}
		l.lengths[len(name)][name] = true
		for i := 0; i+3 <= len(name); i++ {
			g := name[i : i+3]
			bucket := l.grams[g]
			if bucket == nil {
				bucket = map[string]bool{}
				l.grams[g] = bucket
			}
			bucket[name] = true
		}
		return
	}
	delete(l.names, name)
	bucket := l.lengths[len(name)]
	delete(bucket, name)
	if len(bucket) == 0 {
		delete(l.lengths, len(name))
	}
	for i := 0; i+3 <= len(name); i++ {
		g := name[i : i+3]
		bucket := l.grams[g]
		delete(bucket, name)
		if len(bucket) == 0 {
			delete(l.grams, g)
		}
	}
}

// For a query with k allowed edits and k+1 disjoint trigrams, at least
// one trigram must survive every match within k edits. Their union is
// therefore a lossless filter. Short queries fall back to
// the rarest trigram for substring matches plus all feasible lengths
// for edit distance. rankSymbol remains the final authority.
func (l *symbolLexicon) visitCandidates(ctx context.Context, q string, visit func(string)) {
	if len(q) < 3 {
		for name := range l.names {
			if ctx.Err() != nil {
				return
			}
			visit(name)
		}
		return
	}
	k := 1
	if len(q) >= 8 {
		k = 2
	}
	if len(q) < 4 {
		k = 0
	}
	// Pick the cheapest posting within each non-overlapping region.
	// Check previously visited postings instead of allocating a query-sized set.
	if len(q) >= 3*(k+1) {
		var selected [3]string
		for i := 0; i <= k; i++ {
			if ctx.Err() != nil {
				return
			}
			start, end := i*len(q)/(k+1), (i+1)*len(q)/(k+1)
			g := q[start : start+3]
			bucket := l.grams[g]
			for j := start + 1; j+3 <= end && len(bucket) > 0; j++ {
				next := q[j : j+3]
				if b := l.grams[next]; len(b) < len(bucket) {
					g, bucket = next, b
				}
			}
			selected[i] = g
			if (i > 0 && g == selected[0]) || (i > 1 && g == selected[1]) {
				continue
			}
			for name := range bucket {
				if ctx.Err() != nil {
					return
				}
				if (i > 0 && l.grams[selected[0]][name]) || (i > 1 && l.grams[selected[1]][name]) {
					continue
				}
				visit(name)
			}
		}
		return
	}
	// All exact/prefix/substring hits contain every query trigram.
	rarest := l.grams[q[:3]]
	for i := 1; i+3 <= len(q); i++ {
		bucket := l.grams[q[i:i+3]]
		if len(bucket) < len(rarest) {
			rarest = bucket
		}
	}
	for name := range rarest {
		if ctx.Err() != nil {
			return
		}
		visit(name)
	}
	if k > 0 {
		for n := len(q) - k; n <= len(q)+k; n++ {
			if ctx.Err() != nil {
				return
			}
			for name := range l.lengths[n] {
				if ctx.Err() != nil {
					return
				}
				if !rarest[name] {
					visit(name)
				}
			}
		}
	}
}

// For literal substring retrieval, every hit contains all the query
// trigrams; start with the smallest posting and verify the string.
func (l *symbolLexicon) visitSubstring(ctx context.Context, q string, visit func(string)) {
	if len(q) < 3 {
		for n := range l.names {
			if ctx.Err() != nil {
				return
			}
			if strings.Contains(n, q) {
				visit(n)
			}
		}
		return
	}
	bucket := l.grams[q[:3]]
	for i := 1; i+3 <= len(q); i++ {
		next := l.grams[q[i:i+3]]
		if len(next) < len(bucket) {
			bucket = next
		}
		if len(bucket) == 0 {
			return
		}
	}
	for n := range bucket {
		if ctx.Err() != nil {
			return
		}
		if strings.Contains(n, q) {
			visit(n)
		}
	}
}
