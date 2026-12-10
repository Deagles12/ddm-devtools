package main

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSymbolLexiconMatchesFullScan(t *testing.T) {
	rng:=rand.New(rand.NewSource(42))
	names:=[]string{"itembase","itembaze","itembaseextra","aaaaaaa","aaaaaaaa","aaaaaaaaa","abcd","xbcde","abcdef","abcdefgh","abcdefghi","quantity","getquantity","getquantaty","get_quant_ity"}
	for i:=0;i<2000;i++ {
		n:=1+rng.Intn(20)
		b:=make([]byte,n)
		for j:=range b {b[j]="abcdefghi"[rng.Intn(9)]}
		names=append(names,string(b))
	}
	var lex symbolLexicon
	for _,name:=range names {lex.sync(name,true)}
	queries:=append([]string{},names[:15]...)
	for _,name:=range names[15:300] {
		queries=append(queries,name)
		if len(name)>2 {
			queries=append(queries,name[1:],name[:len(name)-1],name[:1]+"x"+name[1:])
		}
	}
	for _,q:=range queries {
		want,got:=map[string]bool{},map[string]bool{}
		for n:=range lex.names {if m,_,_:=rankSymbol(q,n);m!=""{want[n]=true}}
		lex.visitCandidates(context.Background(),q,func(n string){if m,_,_:=rankSymbol(q,n);m!=""{got[n]=true}})
		if !reflect.DeepEqual(got,want){t.Fatalf("query %q: indexed %v != scan %v",q,got,want)}
	}
}

func TestSymbolLexiconDelta(t *testing.T) {
	e,r:=fixture(t)
	p:=filepath.Join(r,"lexicon.c")
	put(t,p,"class UniqueLexicon { void RareMethod() {} }")
	e.refresh(false)
	if !e.classLexicon.names["uniquelexicon"]||!e.methodLexicon.names["raremethod"]{t.Fatal("missing index")}
	put(t,p,"class UpdatedLexicon { void DifferentMethod() {} }")
	e.invalidate();e.refresh(false)
	if e.classLexicon.names["uniquelexicon"]||e.methodLexicon.names["raremethod"]||!e.classLexicon.names["updatedlexicon"]||!e.methodLexicon.names["differentmethod"]{t.Fatal("delta not applied")}
	beforeClasses,beforeMethods:=e.classLexicon,e.methodLexicon
	e.refresh(true)
	if !reflect.DeepEqual(beforeClasses,e.classLexicon)||!reflect.DeepEqual(beforeMethods,e.methodLexicon){t.Fatal("delta/full rebuild mismatch")}
}

func BenchmarkLexiconCandidates(b *testing.B) {
	var lex symbolLexicon
	for i:=0;i<50000;i++{lex.sync(fmt.Sprintf("generatedsymbol%05d",i),true)}
	lex.sync("getinventoryquantity",true)
	q:="getinventoryquantity"
	b.Run("scan",func(b *testing.B){
		b.ReportAllocs()
		for i:=0;i<b.N;i++{for n:=range lex.names{rankSymbol(q,n)}}
	})
	b.Run("indexed",func(b *testing.B){
		b.ReportAllocs()
		for i:=0;i<b.N;i++{lex.visitCandidates(context.Background(),q,func(n string){rankSymbol(q,n)})}
	})
}
