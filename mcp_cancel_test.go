package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMCPCancelWhileWorkersBusy(t *testing.T){
	e,_:=fixture(t)
	reader,writer:=io.Pipe()
	defer reader.Close()
	defer writer.Close()
	started:=make(chan struct{},4)
	release:=make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func(){close(release)})
	cancelled:=make(chan struct{},1)
	output:=&lockedOutput{}
	done:=make(chan error,1)
	go func(){done<-e.serveMCPWithHandler(reader,output,func(ctx context.Context,p json.RawMessage)obj{
		started<-struct{}{}
		select{
		case <-ctx.Done():cancelled<-struct{}{};return obj{}
		case <-release:return obj{}
		}
	})}()
	for _,id:=range []string{"1","2","3","4"}{
		_,err:=io.WriteString(writer,"{\"jsonrpc\":\"2.0\",\"id\":"+id+",\"method\":\"tools/call\",\"params\":{}}\n");if err!=nil{t.Fatal(err)}
	}
	for i:=0;i<4;i++{select{case <-started:case <-time.After(3*time.Second):t.Fatal("workers not started")}}
	// Queue one call, then cancel an active call with every slot occupied.
	_,err:=io.WriteString(writer,"{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"tools/call\",\"params\":{}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":5}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":1}}\n{\"jsonrpc\":\"2.0\",\"id\":6,\"method\":\"ping\"}\n")
	if err!=nil{t.Fatal(err)}
	select{case <-cancelled:case <-time.After(3*time.Second):t.Fatal("active cancellation not delivered")}
	deadline:=time.Now().Add(3*time.Second)
	for !strings.Contains(output.String(),"\"id\":6"){if time.Now().After(deadline){t.Fatal("ping blocked")};time.Sleep(time.Millisecond)}
	if strings.Contains(output.String(),"\"id\":1")||strings.Contains(output.String(),"\"id\":5"){t.Fatal("cancelled response sent")}
	// Return remaining handlers and let the server finish after EOF.
	releaseOnce.Do(func(){close(release)})
	writer.Close()
	select{case err:=<-done:if err!=nil{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("server did not stop")}
	if strings.Contains(output.String(),"\"id\":1")||strings.Contains(output.String(),"\"id\":5"){t.Fatal("cancelled response sent")}
}
type lockedOutput struct{mu sync.Mutex;b strings.Builder}
func(o *lockedOutput)Write(b []byte)(int,error){o.mu.Lock();defer o.mu.Unlock();return o.b.Write(b)}
func(o *lockedOutput)String()string{o.mu.Lock();defer o.mu.Unlock();return o.b.String()}

func TestCancelledContextTools(t *testing.T){
	e,_:=fixture(t)
	ctx,cancel:=context.WithCancel(context.Background());cancel()
	for _,name:=range []string{"get_context","search_symbols","validate_changed","batch"}{
		if _,err:=e.callContext(ctx,name,Args{});err!=context.Canceled{t.Fatal(name,err)}
	}
}
