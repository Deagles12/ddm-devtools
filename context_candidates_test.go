package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexedContextCandidateCompleteness(t *testing.T) {
	e,r:=fixture(t)
	for i:=0;i<30;i++{put(t,filepath.Join(r,fmt.Sprintf("ordinary%02d.c",i)),fmt.Sprintf("class Ordinary%d { void Other() {} }",i))}
	put(t,filepath.Join(r,"inventory","thing.c"),"class Container { void Adjust() {} }")
	put(t,filepath.Join(r,"mixed.c"),"class InventoryHolder { void Count() {} }")
	put(t,filepath.Join(r,"method.c"),"class Example { void InventoryUpdate() {} }")
	put(t,filepath.Join(r,"special.c"),"class A_B { void ProcessQuantity() {} }")
	e.refresh(false)
	for _,q:=range []string{"inventory","InventoryUpdate","ProcessQuantity","inventory quantity","item","A_B quantity","Other"}{
		terms,exact:=contextTerms(q),contextIdentifiers(q)
		got:=e.contextCandidateFilesLocked(context.Background(),terms,exact,"")
		if got==nil{continue}
		for p,entry:=range e.entries{
			for _,c:=range entry.Classes {
				matched:=contextScore(terms,c.Name,e.contextPath(p))>0||exact[strings.ToLower(c.Name)]
				for _,m:=range c.Methods{matched=matched||contextScore(terms,m.Name,"")>0||exact[strings.ToLower(m.Name)]}
				if matched&&!got[p]{t.Fatalf("missed %s for %q",p,q)}
			}
		}
	}
	got:=e.contextCandidateFilesLocked(context.Background(),[]string{"inventory"},nil,"")
	if len(got)!=3 {t.Fatal(got)}
	p:=filepath.Join(r,"inventory","thing.c")
	if err:=os.Remove(p);err!=nil{t.Fatal(err)}
	e.invalidate();e.refresh(false)
	got=e.contextCandidateFilesLocked(context.Background(),[]string{"inventory"},nil,"")
	if len(got)!=2{t.Fatal(got)}
}
