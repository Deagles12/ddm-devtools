package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

const maxPendingMCP = 64
const maxConcurrentMCP = 4

type mcpPending struct {
	id json.RawMessage
	ctx context.Context
	cancel context.CancelFunc
}

// One connection owns its pool. Pending requests are bounded; the scanner
// never waits for a worker slot, so cancellation and ping remain responsive.
type mcpPool struct {
	mu sync.Mutex
	pending map[string]*mcpPending
	slots chan struct{}
	wg sync.WaitGroup
	send func(obj)error
	handle func(context.Context,json.RawMessage)obj
}
func newMCPPool(send func(obj)error,handle func(context.Context,json.RawMessage)obj)*mcpPool{
	return &mcpPool{pending:map[string]*mcpPending{},slots:make(chan struct{},maxConcurrentMCP),send:send,handle:handle}
}
func requestKey(raw json.RawMessage)(string,bool){
	var s string
	if len(raw)==0{return "",false}
	if raw[0]=='"'&&json.Unmarshal(raw,&s)==nil{return "s:"+s,true}
	var n json.Number
	if json.Unmarshal(raw,&n)==nil && n!="" && raw[0]!='n' {return "n:"+string(n),true}
	return "",false
}
func(p *mcpPool)submit(id,params json.RawMessage)error{
	key,ok:=requestKey(id);if !ok{return fmt.Errorf("invalid request id")}
	p.mu.Lock()
	if _,ok=p.pending[key];ok{p.mu.Unlock();return fmt.Errorf("request id already active")}
	if len(p.pending)>=maxPendingMCP{p.mu.Unlock();return fmt.Errorf("server busy: pending request limit reached")}
	ctx,cancel:=context.WithCancel(context.Background())
	job:=&mcpPending{id:id,ctx:ctx,cancel:cancel}
	p.pending[key]=job
	p.wg.Add(1)
	p.mu.Unlock()
	go func(){
		defer p.wg.Done()
		defer cancel()
		var result obj
		select{
		case p.slots<-struct{}{}:
			if ctx.Err()==nil{result=p.handle(ctx,params)}
			<-p.slots
		case <-ctx.Done():
		}
		p.mu.Lock()
		cancelled:=ctx.Err()!=nil
		// Remove only this request; subsequent reuse of an ID is independent.
		delete(p.pending,key)
		p.mu.Unlock()
		if !cancelled{_ = p.send(obj{"jsonrpc":"2.0","id":job.id,"result":result})}
	}()
	return nil
}
func(p *mcpPool)cancel(id json.RawMessage){
	key,ok:=requestKey(id);if !ok{return}
	p.mu.Lock()
	if job:=p.pending[key];job!=nil{job.cancel()}
	p.mu.Unlock()
}
func(p *mcpPool)wait(){p.wg.Wait()}
