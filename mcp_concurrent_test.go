package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConcurrentMCPResponses(t *testing.T){
	e,_:=fixture(t)
	var input strings.Builder
	fmt.Fprintln(&input,"{"+ "\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-11-25\"}}")
	for i:=2;i<=41;i++{
		name,args:="find_class","{\"query\":\"ItemBase\",\"exact\":true}"
		if i%3==0{name,args="refresh_index","{\"force\":true}"}
		if i%3==1{name,args="get_context","{\"query\":\"ItemBase EEInit\",\"budget_bytes\":2048}"}
		fmt.Fprintf(&input,"{\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"tools/call\",\"params\":{\"name\":%q,\"arguments\":%s}}\n",i,name,args)
	}
	var output bytes.Buffer
	if err:=e.serveMCP(strings.NewReader(input.String()),&output);err!=nil{t.Fatal(err)}
	seen:=map[int]bool{}
	for _,line:=range strings.Split(strings.TrimSpace(output.String()),"\n"){
		var response struct{
			ID int
			Result struct{IsError bool}
			Error any
		}
		if err:=json.Unmarshal([]byte(line),&response);err!=nil{t.Fatal("invalid JSON response",line,err)}
		if response.ID<1||response.ID>41||seen[response.ID]||response.Result.IsError||response.Error!=nil{t.Fatal(line)}
		seen[response.ID]=true
	}
	if len(seen)!=41{t.Fatal("missing responses",len(seen))}
}
