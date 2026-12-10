package main

import (
	"encoding/binary"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
)

const maxWatchPaths=512

type watchBatch struct {paths []string;full,degraded bool}
type watchQueue struct {
	mu sync.Mutex
	paths map[string]bool
	full,degraded bool
	wake chan struct{}
}

func newWatchQueue()*watchQueue{
	return &watchQueue{paths:map[string]bool{},wake:make(chan struct{},1)}
}
func(q *watchQueue)add(paths []string,full,degraded bool){
	q.mu.Lock()
	q.degraded=q.degraded||degraded
	q.full=q.full||full||degraded
	if !q.full {
		for _,p:=range paths{
			q.paths[p]=true
			if len(q.paths)>maxWatchPaths{q.full=true;break}
		}
	}
	if q.full{clear(q.paths)}
	// Signal after updating the pending set. A full channel means work
	// is already scheduled; it never means a path was discarded.
	select{case q.wake<-struct{}{}:default:}
	q.mu.Unlock()
}
func(q *watchQueue)take()watchBatch{
	q.mu.Lock()
	defer q.mu.Unlock()
	b:=watchBatch{full:q.full,degraded:q.degraded}
	for p:=range q.paths{b.paths=append(b.paths,p)}
	sort.Strings(b.paths)
	clear(q.paths)
	q.full,q.degraded=false,false
	return b
}

// FILE_NOTIFY_INFORMATION: next offset, action, byte length, UTF-16 name.
// Malformed records and unsupported actions trigger full reconciliation.
func decodeWatchNames(data []byte)([]string,bool){
	var out []string
	for {
		if len(data)<12{return nil,false}
		next:=int(binary.LittleEndian.Uint32(data[:4]))
		action:=binary.LittleEndian.Uint32(data[4:8])
		n:=int(binary.LittleEndian.Uint32(data[8:12]))
		if action<1||action>5||n<=0||n%2!=0||n>len(data)-12{return nil,false}
		name:=make([]uint16,n/2)
		for i:=range name{name[i]=binary.LittleEndian.Uint16(data[12+2*i:14+2*i])}
		s:=string(utf16.Decode(name))
		if strings.ContainsRune(s,0)||strings.ContainsRune(s,'�'){return nil,false}
		out=append(out,s)
		if next==0{return out,true}
		if next<12+n||next%4!=0||next>len(data)-12{return nil,false}
		data=data[next:]
	}
}
