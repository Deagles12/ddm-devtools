package main

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func TestV3ReferencesAndRefresh(t *testing.T){
 e,r:=fixture(t)
 p:=filepath.Join(r,"4_World","ref.c")
 put(t,p,"class R { void Test() { // SetHealth(2)\n Print(\"SetHealth(1)\"); a.SetHealth(1); } }")
 e.refresh(false)
 v,err:=e.findReferences("SetHealth",20,p)
 if err!=nil||v["total"]!=1{t.Fatal(v,err)}
 ref:=v["results"].([]CallRef)[0];if ref.Receiver!="a"||ref.Line!=2{t.Fatal(ref)}
 put(t,p,"class R { void Test() { a.Other(); } }")
 e.invalidate();e.refresh(false)
 v,_=e.findReferences("SetHealth",20,p);if v["total"]!=0{t.Fatal(v)}
}
func TestV3ReferencePersistence(t *testing.T){
 e,r:=fixture(t);t.Setenv("DDM_DEVTOOLS_HOME",t.TempDir());e.persist=true;e.refresh(false)
 next,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)};next.persist=true;next.loadCache();s:=next.refresh(false)
 if s["files_parsed"]!=0{t.Fatal(s)}
 v,err:=next.findReferences("EEInit",20,"");if err!=nil||v["total"].(int)<2{t.Fatal(v,err)}
}
func TestV3CallAndOverride(t *testing.T){
 r:=t.TempDir();p:=filepath.Join(r,"4_World","test.c")
 put(t,p,"class Base { void Apply(float amount, int count = 1) {} void Foo(array<ref ItemBase> items) {} }\nclass Good: Base { override void Apply(float amount, int count = 1) {} }\nclass Bad: Base { override void Apply(string amount, int count) {} }\nmodded class Good { override void Apply(float amount, int count = 1) {} }")
 e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
 argc:=1;v,err:=e.checkCall("Good","Apply",&argc,[]string{"float"},20)
 if err!=nil||v["exact_type_matches"].(int)<1{t.Fatal(v,err)}
 argc=3;v,err=e.checkCall("Good","Apply",&argc,nil,20)
 if err!=nil||v["status"]!="no_known_arity_match"{t.Fatal(v,err)}
 v,err=e.validateEnforce(r,20);if err!=nil||v["total_findings"]!=1{t.Fatal(v,err)}
 shape,ok:=methodShape(Method{Name:"Foo",Signature:"void Foo(array<ref ItemBase> items)"})
 if !ok||len(shape.Types)!=1||shape.Types[0]!="array<refItemBase>"{t.Fatal(shape,ok)}
}
func TestV3DaemonAuthAndFence(t *testing.T){
 e,_:=fixture(t);host:="127.0.0.1:12345";token:=strings.Repeat("a",64);handler:=e.daemonHandler(host,token)
 send:=func(auth,body string)*httptest.ResponseRecorder{
  req:=httptest.NewRequest("POST","http://"+host+"/call",strings.NewReader(body));req.Header.Set("Authorization",auth)
  w:=httptest.NewRecorder();handler.ServeHTTP(w,req);return w
 }
 body:= "{"+ "\"Name\":\"find_class\",\"Arguments\":{\"query\":\"ItemBase\"}}"
 if w:=send("",body);w.Code!=http.StatusUnauthorized{t.Fatal(w.Code)}
 if w:=send("Bearer "+token,body);w.Code!=http.StatusOK||!strings.Contains(w.Body.String(),"ItemBase"){t.Fatal(w.Code,w.Body)}
 b,_:=json.Marshal(daemonRequest{"read_source",Args{Path:filepath.Join(t.TempDir(),"outside.c")}})
 w:=send("Bearer "+token,string(b));var response daemonResponse
 if json.Unmarshal(w.Body.Bytes(),&response)!=nil||response.Error==""{t.Fatal(w.Body)}
}
func TestV3WatcherInvalidates(t *testing.T){
 e,_:=fixture(t);e.refresh(false)
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 events:=newWatchQueue();go e.watchIndex(ctx,events,time.Hour)
 p:=filepath.Join(e.roots[0],"new.c")
 put(t,p,"class Fresh {}");events.add([]string{p},false,false)
 deadline:=time.Now().Add(3*time.Second)
 for time.Now().Before(deadline){stats:=e.stats();if stats["classes"]==4&&stats["path_refreshes"]==1{return};time.Sleep(30*time.Millisecond)}
 t.Fatal("watch invalidation did not refresh")
}

func TestEnforceExtendsInheritance(t *testing.T) {
 r := t.TempDir()
 p := filepath.Join(r, "4_World", "extends.c")
 put(t,p,"class ActionBase { void CreateConditionComponents() {} }\nclass ActionInteractBase extends ActionBase {}\nclass DDMActionTrade extends ActionInteractBase { override void CreateConditionComponents() {} }\nclass Bad extends ActionInteractBase { override void CreateConditionComponents(int count) {} }")
 e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
 v,err:=e.validateEnforce(r,20)
 if err!=nil||v["total_findings"]!=1{t.Fatal(v,err)}
 findings:=v["findings"].([]Finding)
 if findings[0].Kind!="override_signature_unconfirmed"||!strings.Contains(findings[0].Message,"Bad.CreateConditionComponents"){t.Fatal(findings)}
 argc:=0
 v,err=e.checkCall("ActionInteractBase","CreateConditionComponents",&argc,nil,20)
 if err!=nil||v["arity_matches"]!=1{t.Fatal(v,err)}
}
