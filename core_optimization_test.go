package main

import (
	"context"
	"strings"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAuxiliaryIndexesTrackChanges(t *testing.T) {
	e,r:=fixture(t)
	p:=filepath.Join(r,"child.c")
	put(t,p,"class Child extends ItemBase { void UniqueMethod(int a) {} }")
	e.refresh(false)
	if len(e.children["itembase"])!=1||len(e.pathsByName["child.c"])!=1 { t.Fatal("missing auxiliary index") }
	var sig string
	for _,c:=range e.children["itembase"] { for _,m:=range c.Methods { sig=m.Signature } }
	if sig==""||e.shapes[sig].count!=1 { t.Fatal("missing shape",sig) }
	v,err:=e.checkCall("Child","UniqueMethod",nil,nil,10)
	if err!=nil||v["unknown_shapes"]!=0 { t.Fatal(v,err) }
	put(t,p,"class Child extends EntityAI { void Replacement() {} }")
	e.invalidate()
	e.refresh(false)
	if len(e.children["itembase"])!=0||len(e.children["entityai"])!=2 { t.Fatal(e.children) }
	if _,ok:=e.shapes[sig];ok { t.Fatal("obsolete shape retained") }
	children,paths,shapes:=e.children,e.pathsByName,e.shapes
	e.refresh(true)
	if !reflect.DeepEqual(children,e.children)||!reflect.DeepEqual(paths,e.pathsByName)||!reflect.DeepEqual(shapes,e.shapes) { t.Fatal("delta differs from full rebuild") }
	if err:=os.Remove(p);err!=nil { t.Fatal(err) }
	e.invalidate()
	e.refresh(false)
	if len(e.pathsByName["child.c"])!=0||len(e.children["entityai"])!=1 { t.Fatal("deleted entry retained") }
}

func TestSharedShapeLifetime(t *testing.T) {
	e,r:=fixture(t)
	a,b:=filepath.Join(r,"a.c"),filepath.Join(r,"b.c")
	put(t,a,"class A { void Shared(int x) {} }")
	put(t,b,"class B { void Shared(int x) {} }")
	e.refresh(false)
	sig:=e.byName["a"][0].Methods[0].Signature
	if e.shapes[sig].count!=2 { t.Fatal(e.shapes[sig]) }
	if err:=os.Remove(a);err!=nil { t.Fatal(err) }
	e.invalidate()
	e.refresh(false)
	if e.shapes[sig].count!=1 { t.Fatal(e.shapes[sig]) }
	if err:=os.Remove(b);err!=nil { t.Fatal(err) }
	e.invalidate()
	e.refresh(false)
	if _,ok:=e.shapes[sig];ok { t.Fatal("unused signature retained") }
}

func TestLogLineIteratorParity(t *testing.T) {
	for _,input:=range []string{"","a","a\n","\na\n\n","a\r\nb"} {
		var got []string
		for i,line:=range logLines(input) {
			if i!=len(got){t.Fatal(i)}
			got=append(got,line)
		}
		if !reflect.DeepEqual(got,strings.Split(input,"\n")){t.Fatal(got,input)}
	}
}

func TestCancelledAnalysis(t *testing.T) {
	e,r:=fixture(t)
	ctx,cancel:=context.WithCancel(context.Background())
	cancel()
	if _,err:=e.findReferencesContext(ctx,"EEInit",5,"");err!=context.Canceled{t.Fatal(err)}
	if _,err:=e.validateEnforceContext(ctx,r,5);err!=context.Canceled{t.Fatal(err)}
	if _,err:=e.impactAnalysisContext(ctx,Args{Class:"ItemBase"});err!=context.Canceled{t.Fatal(err)}
	if _,err:=e.diagnoseLogContext(ctx,Args{Path:r});err!=context.Canceled{t.Fatal(err)}
	if _,err:=e.logsContext(ctx,r,5);err!=context.Canceled{t.Fatal(err)}
	if _,_,err:=parseDiagnosticEventsContext(ctx,[]byte("ERROR\n"),5);err!=context.Canceled{t.Fatal(err)}
}
