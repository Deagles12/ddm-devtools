package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// trimRows keeps output usable even when a few source paths or signatures are large.
// Metadata fields remain intact; each removed section is explicitly flagged.
func trimRows(out obj, keys ...string) (obj,error) {
	for {
		b,err:=json.Marshal(out)
		if err!=nil{return nil,err}
		if len(b)<=28000{return out,nil}
		removed:=false
		for _,key:=range keys {
			rows,ok:=out[key].([]obj)
			if !ok||len(rows)==0{continue}
			out[key]=rows[:len(rows)-1]
			out[key+"_truncated"]=true
			removed=true
			break
		}
		if !removed{return nil,fmt.Errorf("response metadata exceeds size limit")}
	}
}

// Impact is a conservative graph of explicit inheritance and lexical method-name
// references. A lexical match is not proof of a call to the selected class.
func (e *Engine) impactAnalysis(a Args)(obj,error){
	return e.impactAnalysisContext(context.Background(),a)
}
func (e *Engine) impactAnalysisContext(ctx context.Context,a Args)(obj,error){
	if err:=ctx.Err();err!=nil{return nil,err}
	if !ident(a.Class)||len(a.Class)>256{return nil,fmt.Errorf("class must be an identifier")}
	if a.Query!=""&&(!ident(a.Query)||len(a.Query)>256){return nil,fmt.Errorf("query must be a method identifier")}
	var scope string
	if a.Path!=""&&a.Path!="."{var err error;scope,err=e.safe(a.Path);if err!=nil{return nil,err}}
	e.ensureIndex()
	e.mu.RLock()
	defer e.mu.RUnlock()
	e.lookups.Add(1)
	const maxNodes=256
	target:=strings.ToLower(a.Class)
	// Only sort names for visited parents; the reverse graph is indexed.
	children:=func(parent string)[]string {
		defs:=e.children[parent]
		names:=make([]string,0,len(defs))
		for _,c:=range defs { names=append(names,strings.ToLower(c.Name)) }
		sort.Strings(names)
		return names
	}
	type node struct{key string;depth int}
	queue:=[]node{{target,0}}
	seen:=map[string]bool{target:true}
	graphLimited:=false
	for i:=0;i<len(queue);i++{
		if err:=ctx.Err();err!=nil{return nil,err}
		v:=queue[i]
		for _,child:=range children(v.key){
			if seen[child]{continue}
			if len(queue)>=maxNodes{graphLimited=true;continue}
			seen[child]=true
			queue=append(queue,node{child,v.depth+1})
		}
	}
	n:=min(limit(a.Limit),40)
	declarations:=[]obj{}
	references:=[]obj{}
	overrides:=[]obj{}
	declTotal,refTotal,overrideTotal:=0,0,0
	for _,v:=range queue{
		if err:=ctx.Err();err!=nil{return nil,err}
		for _,c:=range e.byName[v.key]{
			if scope!=""&&!within(scope,c.File){continue}
			declTotal++
			if len(declarations)<n{
				declarations=append(declarations,obj{"class":c.Name,"base":c.Base,"modded":c.Modded,"file":c.File,"line":c.Line,"depth":v.depth})
			}
			if a.Query==""{continue}
			for _,m:=range c.Methods{
				if m.Name!=a.Query{continue}
				overrideTotal++
				if len(overrides)<n{overrides=append(overrides,obj{"class":c.Name,"file":c.File,"line":m.Line,"signature":m.Signature,"depth":v.depth})}
			}
		}
	}
	if a.Query!=""{
		for _,ref:=range e.refs[strings.ToLower(a.Query)]{
			if err:=ctx.Err();err!=nil{return nil,err}
			if scope!=""&&!within(scope,ref.File){continue}
			if ref.Symbol!=a.Query{continue}
			refTotal++
			if len(references)<n{
				references=append(references,obj{"file":ref.File,"line":ref.Line,"receiver":ref.Receiver,"kind":ref.Kind})
			}
		}
	}
	truncatedFiles:=e.truncatedFilesLocked(scope)
	return trimRows(obj{"class":a.Class,"method":a.Query,"class_indexed":len(e.byName[target])>0,"descendant_names":len(queue)-1,"graph_truncated":graphLimited,"declarations":declarations,"declarations_total":declTotal,"declarations_truncated":declTotal>len(declarations),"method_declarations":overrides,"method_declarations_total":overrideTotal,"method_declarations_truncated":overrideTotal>len(overrides),"reference_candidates":references,"reference_candidates_total":refTotal,"reference_candidates_truncated":refTotal>len(references),"skipped_files":e.skipped,"reference_truncated_files":truncatedFiles,"note":"Explicit inheritance only. Method-name references are lexical candidates, not resolved callers; unrelated classes may match. Scope filters returned evidence, not graph traversal."},"reference_candidates","method_declarations","declarations")
}

// DayZ logs can report virtual mod paths or relative filenames. We never open
// these directly: only match them against the configured, indexed source files.
var logFrameRE=regexp.MustCompile("(?i)([a-z0-9_./\\\\:-]+\\.c)\\s*(?::|\\(|\\s+line\\s+)\\s*([0-9]{1,9})\\)?")
var logFileRE=regexp.MustCompile("(?i)^\\s*(?:file|script)\\s*:\\s*['\"]?([a-z0-9_./\\\\:-]+\\.c)['\"]?")
var logLineRE=regexp.MustCompile("(?i)^\\s*line\\s*:\\s*([0-9]{1,9})")
var logFunctionRE=regexp.MustCompile("(?i)^\\s*(?:function|method)\\s*:\\s*['\"]?([a-z0-9_:.~]+)")
func slashLower(s string)string{return strings.ToLower(strings.ReplaceAll(s,"\\","/"))}
func boundedLogText(s string)string{
	s=strings.TrimSpace(s)
	r:=[]rune(s)
	if len(r)>400{return string(r[:400])+"…"}
	return s
}

type diagnosticEvent struct{
	line int
	message string
	file string
	sourceLine int
	function string
}
func parseDiagnosticEvents(b []byte,maxEvents int)([]diagnosticEvent,int){
	events,total,_:=parseDiagnosticEventsContext(context.Background(),b,maxEvents)
	return events,total
}
func parseDiagnosticEventsContext(ctx context.Context,b []byte,maxEvents int)([]diagnosticEvent,int,error){
	events:=[]diagnosticEvent{}
	total:=0
	var current *diagnosticEvent
	// Associate a small following block with the triggering error only.
	for i,line:=range logLines(string(b)){
		if err:=ctx.Err();err!=nil{return nil,0,err}
		if issueRE.MatchString(line){
			total++
			current=nil
			if len(events)<maxEvents{
				events=append(events,diagnosticEvent{line:i+1,message:boundedLogText(stampRE.ReplaceAllString(line,""))})
				current=&events[len(events)-1]
			}
		}
		if current==nil||i+1-current.line>12{current=nil;continue}
		if m:=logFrameRE.FindStringSubmatch(line);m!=nil&&current.sourceLine==0{
			current.file=m[1];current.sourceLine,_=strconv.Atoi(m[2])
		}
		if m:=logFileRE.FindStringSubmatch(line);m!=nil&&current.file==""{current.file=m[1]}
		if m:=logLineRE.FindStringSubmatch(line);m!=nil&&current.sourceLine==0{current.sourceLine,_=strconv.Atoi(m[1])}
		if m:=logFunctionRE.FindStringSubmatch(line);m!=nil&&current.function==""{current.function=m[1]}
	}
	return events,total,nil
}
func pathNameKey(p string)string {
	p=strings.Trim(slashLower(p),"/")
	return p[strings.LastIndex(p,"/")+1:]
}

func pathMatchScore(logPath,indexedPath string)int{
	a,b:=strings.Trim(slashLower(logPath),"/"),strings.Trim(slashLower(indexedPath),"/")
	if a==""||b==""{return 0}
	if a==b{return 100000}
	as,bs:=strings.Split(a,"/"),strings.Split(b,"/")
	score:=0
	for i,j:=len(as)-1,len(bs)-1;i>=0&&j>=0&&as[i]==bs[j];i,j=i-1,j-1{score++}
	return score
}

func (e *Engine) diagnoseLog(a Args)(obj,error){
	return e.diagnoseLogContext(context.Background(),a)
}
func (e *Engine) diagnoseLogContext(ctx context.Context,a Args)(obj,error){
	if err:=ctx.Err();err!=nil{return nil,err}
	if a.Path==""||a.Path=="."{return nil,fmt.Errorf("path to a log file is required")}
	p,err:=e.safe(a.Path)
	if err!=nil{return nil,err}
	b,err:=readBound(p,maxLog)
	if err!=nil{return nil,err}
	events,total,err:=parseDiagnosticEventsContext(ctx,b,min(limit(a.Limit),20))
	if err!=nil{return nil,err}
	e.ensureIndex()
	e.mu.RLock()
	e.lookups.Add(1)
	// Copy only matching filename buckets while holding the read lock.
	// Full suffix scoring still resolves ties and ambiguous virtual paths.
	paths:=map[string][]string{}
	for _,event:=range events {
		key:=pathNameKey(event.file)
		if _,ok:=paths[key];!ok { paths[key]=append([]string(nil),e.pathsByName[key]...) }
	}
	skipped:=e.skipped
	e.mu.RUnlock()
	rows:=[]obj{}
	for _,event:=range events{
		if err:=ctx.Err();err!=nil{return nil,err}
		row:=obj{"log_line":event.line,"message":event.message,"source_status":"no_frame"}
		if event.function!=""{row["function"]=event.function}
		if event.file!=""{
			row["reported_file"]=event.file
			row["reported_line"]=event.sourceLine
			best:=0
			matches:=[]string{}
			count:=0
			for _,path:=range paths[pathNameKey(event.file)]{
				if err:=ctx.Err();err!=nil{return nil,err}
				score:=pathMatchScore(event.file,path)
				if score==0||score<best{continue}
				if score>best{best=score;matches=matches[:0];count=0}
				count++
				if len(matches)<5{matches=append(matches,path)}
			}
			switch{
			case count==0:row["source_status"]="not_indexed"
			case count>1:row["source_status"]="ambiguous";row["candidates"]=matches;row["candidate_count"]=count
			default:
				row["source_status"]="matched_path_candidate"
				row["source_file"]=matches[0]
				row["path_match_score"]=best
				if event.sourceLine>0&&event.sourceLine<100000000{
					from,to:=max(1,event.sourceLine-3),event.sourceLine+3
					v,err:=e.source(matches[0],from,to)
					if err==nil&&v["total_lines"].(int)>=event.sourceLine{row["source"]=v["lines"]}else{row["source_status"]="line_unavailable"}
				}
			}
		}
		rows=append(rows,row)
	}
	return trimRows(obj{"file":p,"matching_lines":total,"events":rows,"events_truncated":total>len(rows),"skipped_files":skipped,"note":"Log keyword and path correlation only. Repeated or cascading errors are not automatically proven root causes. Source revisions may differ from the running game."},"events")
}

func intelligenceTools()[]obj{
	str:=obj{"type":"string"}
	num:=obj{"type":"integer","minimum":1,"maximum":100}
	return []obj{
		tool("impact_analysis","Trace explicit descendant classes, matching method declarations and lexical reference candidates.",schema(obj{"class":str,"query":str,"path":str,"limit":num},"class")),
		tool("diagnose_log","Correlate DayZ error frames with allowed indexed source paths and bounded excerpts.",schema(obj{"path":str,"limit":num},"path")),
	}
}
