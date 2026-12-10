package main

import (
	"context"
	"os"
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
