package main

import "sync"

// Small bounded FIFO cache. Entries contain immutable ranking metadata only.
// A whole-index delta invalidates both caches before publishing new buckets.
const rankCacheLimit = 32

type rankCache[K comparable,V any] struct {
	mu sync.Mutex
	values map[K]V
	order []K
}

func (c *rankCache[K,V]) get(k K)(V,bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v,ok:=c.values[k]
	return v,ok
}
func (c *rankCache[K,V]) put(k K,v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.values==nil {c.values=make(map[K]V)}
	if _,ok:=c.values[k];!ok {
		if len(c.order)>=rankCacheLimit {
			delete(c.values,c.order[0])
			copy(c.order,c.order[1:])
			c.order=c.order[:len(c.order)-1]
		}
		c.order=append(c.order,k)
	}
	c.values[k]=v
}
func (c *rankCache[K,V]) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values=nil
	c.order=nil
}

type contextRankKey struct {query,scope string; limit int}
type contextRankResult struct {hits []contextHit; total int}
type symbolRankKey struct {query,kind string}

func contextDefaults(a Args,identifiers,terms int)(budget,n int) {
	budget,n=a.BudgetBytes,min(limit(a.Limit),32)
	if budget!=0 {return}
	switch {
	case identifiers==1 && terms<=4: budget,n=2048,3
	case identifiers<=3 && terms<=8: budget,n=4096,5
	case terms<=12: budget,n=6144,8
	default: budget,n=12288,12
	}
	if a.Limit>0 {
		n=min(limit(a.Limit),32)
		budget=min(12288,max(budget,512*n))
	}
	return
}
