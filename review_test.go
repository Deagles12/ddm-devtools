package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDeclarationDelta(t *testing.T){
	before,err:=apiDeclarations([]byte("class A { void F(int n) {} void F(float n) {} }"),"a.c",".")
	if err!=nil{t.Fatal(err)}
	after,err:=apiDeclarations([]byte("class A { void F( float n ) { Print(1); } void F(string n) {} }"),"a.c",".")
	if err!=nil{t.Fatal(err)}
	removed,added:=declarationDelta(before,after)
	if len(removed)!=1||len(added)!=1||removed[0].Name!="F"||added[0].Name!="F"{t.Fatal(removed,added)}
}
func TestReviewDiffWorkingTree(t *testing.T){
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git not installed")}
	r:=t.TempDir()
	git:=func(args ...string){t.Helper();cmd:=exec.Command("git",append([]string{"-C",r},args...)...);if b,err:=cmd.CombinedOutput();err!=nil{t.Fatal(string(b),err)}}
	git("init")
	p:=filepath.Join(r,"api.c")
	put(t,p,"class A { void F(int n) {} }")
	put(t,filepath.Join(r,"deleted.c"),"class Deleted {}")
	git("add",".")
	git("-c","user.name=Test","-c","user.email=test@example.invalid","-c","commit.gpgsign=false","commit","-m","initial")
	put(t,p,"class A { void F(string n) {} }")
	put(t,filepath.Join(r,"new.c"),"class NewClass {}")
	if err:=os.Remove(filepath.Join(r,"deleted.c"));err!=nil{t.Fatal(err)}
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.reviewDiff(context.Background(),Args{Path:r})
	if err!=nil||v["checked_scripts"]!=3{t.Fatal(v,err)}
	rows:=v["results"].([]obj)
	if len(rows)!=3||rows[0]["removed_total"]!=1||rows[0]["added_total"]!=1||rows[1]["removed_total"]!=1||rows[2]["added_total"]!=1{t.Fatal(rows)}
	if _,err=e.reviewDiff(context.Background(),Args{Path:t.TempDir()});err==nil{t.Fatal("outside root accepted")}
}

func TestReviewBatchObjectFraming(t *testing.T) {
	id:=strings.Repeat("a",40)
	source:="class Deleted {}"
	blobs:=[]oldTreeBlob{{"deleted.c",id,len(source)},{"nested/a.c",id,len(source)}}
	record:=fmt.Sprintf("%s blob %d\n%s\n",id,len(source),source)
	out,err:=parseReviewBatch([]byte(record+record),blobs,".")
	if err!=nil||!out["deleted.c"].exists||len(out["deleted.c"].declarations)!=1||len(out["nested/a.c"].declarations)!=1{t.Fatal(out,err)}
	for _,bad:=range []string{record,record+record+"extra",strings.Replace(record+record,id,strings.Repeat("b",40),1),strings.TrimSuffix(record+record,"\n")} {
		if _,err:=parseReviewBatch([]byte(bad),blobs,".");err==nil{t.Fatal("accepted malformed batch")}
	}
}

func TestReviewDiffDeletedNestedLiteralPaths(t *testing.T) {
	if _,err:=exec.LookPath("git");err!=nil{t.Skip("git not installed")}
	r:=t.TempDir()
	git:=func(args ...string){t.Helper();cmd:=exec.Command("git",append([]string{"-C",r},args...)...);if b,err:=cmd.CombinedOutput();err!=nil{t.Fatal(string(b),err)}}
	git("init")
	for _,name:=range []string{"nested/with space.c","nested/bracket[1].c","same.c"}{
		put(t,filepath.Join(r,filepath.FromSlash(name)),"class Removed {}")
	}
	git("add",".")
	git("-c","user.name=Test","-c","user.email=test@example.invalid","-c","commit.gpgsign=false","commit","-m","initial")
	for _,name:=range []string{"nested/with space.c","nested/bracket[1].c","same.c"}{
		if err:=os.Remove(filepath.Join(r,filepath.FromSlash(name)));err!=nil{t.Fatal(err)}
	}
	put(t,filepath.Join(r,"new.c"),"class New {}")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.reviewDiff(context.Background(),Args{Path:r})
	if err!=nil||v["checked_scripts"]!=4{t.Fatal(v,err)}
	for _,row:=range v["results"].([]obj){
		if row["path"]=="new.c"{if row["added_total"]!=1||row["removed_total"]!=0{t.Fatal(row)}}else if row["removed_total"]!=1||row["added_total"]!=0{t.Fatal(row)}
	}
}
