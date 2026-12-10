package main

import (
 "bytes"
 "context"
 "crypto/rand"
 "crypto/sha256"
 "crypto/subtle"
 "encoding/binary"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "os"
 "path/filepath"
 "strings"
 "time"
)

type daemonInfo struct { Version,Address,Token,Key string }
type daemonRequest struct { Name string; Arguments Args }
type daemonResponse struct { Value json.RawMessage; Error string }

func (e *Engine) daemonConfig()(string,string,string,error){
 if dataDir()=="" {return "","","",errors.New("application data directory unavailable")}
 dir,err:=filepath.Abs(dataDir());if err!=nil{return "","","",err}
 h:=sha256.Sum256([]byte(dir+"\x00"+strings.Join(e.roots,"\x00")))
 key:=hex.EncodeToString(h[:16])
 address:=fmt.Sprintf("127.0.0.1:%d",30000+int(binary.BigEndian.Uint16(h[16:18]))%20000)
 return filepath.Join(dir,"daemon",key+".json"),address,key,nil
}
var sharedDaemonClient = &http.Client{
 Timeout: 60*time.Second,
 Transport: &http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:500*time.Millisecond}).DialContext,MaxIdleConns:16,MaxIdleConnsPerHost:8,IdleConnTimeout:15*time.Second},
 CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse},
}
func daemonHTTPClient()*http.Client { return sharedDaemonClient }
func (e *Engine) dispatch(name string,a Args)(any,error){
 return e.dispatchContext(context.Background(),name,a)
}
func (e *Engine) dispatchContext(ctx context.Context,name string,a Args)(any,error){
 if err:=ctx.Err();err!=nil{return nil,err}
 if !e.persist{return e.callContext(ctx,name,a)}
 file,address,key,err:=e.daemonConfig();if err!=nil{return e.callContext(ctx,name,a)}
 b,err:=readBound(file,8192);if err!=nil{return e.callContext(ctx,name,a)}
 var d daemonInfo
 if json.Unmarshal(b,&d)!=nil||d.Version!=version||d.Address!=address||d.Key!=key||len(d.Token)!=64{return e.callContext(ctx,name,a)}
 payload,err:=json.Marshal(daemonRequest{name,a});if err!=nil{return nil,err}
 req,err:=http.NewRequestWithContext(ctx,"POST","http://"+address+"/call",bytes.NewReader(payload));if err!=nil{return nil,err}
 req.Header.Set("Authorization","Bearer "+d.Token);req.Header.Set("Content-Type","application/json")
 client:=daemonHTTPClient()
 res,err:=client.Do(req)
 if err!=nil{
  var op *net.OpError
  if errors.As(err,&op)&&op.Op=="dial"{return e.callContext(ctx,name,a)}
  return nil,fmt.Errorf("shared daemon request failed: %w",err)
 }
 defer res.Body.Close()
 if res.StatusCode!=http.StatusOK{return nil,fmt.Errorf("shared daemon returned HTTP %d; restart it if stale",res.StatusCode)}
 b,err=io.ReadAll(io.LimitReader(res.Body,128001));if err!=nil{return nil,err};if len(b)>128000{return nil,errors.New("oversized daemon response")}
 var result daemonResponse
 if err=json.Unmarshal(b,&result);err!=nil{return nil,err}
 if result.Error!=""{return nil,errors.New(result.Error)}
 return result.Value,nil
}

func (e *Engine) daemonHandler(address,token string)http.Handler{
 sem:=make(chan struct{},8)
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.Host!=address||r.URL.Path!="/call"||r.Method!="POST"||r.Header.Get("Origin")!="" {http.Error(w,"not found",404);return}
  if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")),[]byte("Bearer "+token))!=1{http.Error(w,"unauthorized",401);return}
  select{case sem<-struct{}{}:defer func(){<-sem}();default:http.Error(w,"busy",429);return}
  r.Body=http.MaxBytesReader(w,r.Body,1<<20)
  var req daemonRequest
  dec:=json.NewDecoder(r.Body);dec.DisallowUnknownFields()
  if err:=dec.Decode(&req);err!=nil{http.Error(w,"invalid request",400);return}
  var extra any;if dec.Decode(&extra)!=io.EOF{http.Error(w,"invalid trailing data",400);return}
  value,err:=e.callContext(r.Context(),req.Name,req.Arguments)
  var out daemonResponse
  if err!=nil{out.Error=err.Error()}else{
   b,er:=compactResult(value);if er!=nil{out.Error=er.Error()}else{out.Value=json.RawMessage(b)}
  }
  w.Header().Set("Content-Type","application/json")
  w.Header().Set("Cache-Control","no-store")
  json.NewEncoder(w).Encode(out)
 })
}

func (e *Engine) invalidate(){
 e.mu.Lock();e.last=time.Time{};e.generation++;e.mu.Unlock()
}
func (e *Engine) watchIndex(ctx context.Context,events *watchQueue,fallback time.Duration){
 timer:=time.NewTicker(fallback);defer timer.Stop()
 lastFull:=time.Now()
 full:=func(){e.invalidate();e.refresh(false);lastFull=time.Now()}
 for{
  select{
  case <-ctx.Done():return
  case <-events.wake:
   // Coalesce a short burst, including atomic editor saves.
   select{case <-time.After(25*time.Millisecond):case <-ctx.Done():return}
   batch:=events.take()
   if batch.degraded {e.mu.Lock();e.watchHealthy=false;e.mu.Unlock()}
   if batch.full {full();continue}
   if len(batch.paths)>0 {e.refreshPaths(batch.paths)}
  case <-timer.C:
   e.mu.RLock();window:=e.refreshWindowLocked();e.mu.RUnlock()
   // Independent of the last partial refresh. Frequent edits cannot
   // postpone reconciliation forever.
   if time.Since(lastFull)>=window {full()}
  }
 }
}

func (e *Engine) serveDaemon()error{
 if !e.persist{return errors.New("daemon requires cache enabled")}
 file,address,key,err:=e.daemonConfig();if err!=nil{return err}
 l,err:=net.Listen("tcp4",address);if err!=nil{return fmt.Errorf("daemon already running or port occupied: %w",err)};defer l.Close()
 tokenBytes:=make([]byte,32);if _,err=rand.Read(tokenBytes);err!=nil{return err}
 token:=hex.EncodeToString(tokenBytes)
 if err=os.MkdirAll(filepath.Dir(file),0700);err!=nil{return err}
 b,err:=json.Marshal(daemonInfo{version,address,token,key});if err!=nil{return err}
 f,err:=os.CreateTemp(filepath.Dir(file),"endpoint-*.tmp");if err!=nil{return err};defer os.Remove(f.Name())
 _,err=f.Write(b);closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
 if err=os.Rename(f.Name(),file);err!=nil{return err};defer os.Remove(file)
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 events:=newWatchQueue()
 mode,healthy:=startRootWatchers(e.roots,events)
 e.mu.Lock();e.watchHealthy=healthy;e.mu.Unlock()
 e.refresh(false)
 go e.watchIndex(ctx,events,5*time.Second)
 fmt.Fprintf(os.Stderr,"DDM DevTools %s shared daemon: %s (watcher: %s; Ctrl+C to stop)\n",version,address,mode)
 server:=&http.Server{Handler:e.daemonHandler(address,token),ReadHeaderTimeout:3*time.Second,ReadTimeout:10*time.Second,WriteTimeout:55*time.Second,IdleTimeout:20*time.Second,MaxHeaderBytes:8192}
 return server.Serve(l)
}
