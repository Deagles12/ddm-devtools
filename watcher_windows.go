package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func startRootWatchers(roots []string,events *watchQueue)(string,bool){
	healthy:=true
	for _,root:=range roots{
		name,err:=syscall.UTF16PtrFromString(root)
		if err!=nil{healthy=false;continue}
		h,err:=syscall.CreateFile(name,1,syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,nil,syscall.OPEN_EXISTING,syscall.FILE_FLAG_BACKUP_SEMANTICS,0)
		if err!=nil{
			healthy=false
			fmt.Fprintf(os.Stderr,"Watcher unavailable for %s: %v; using periodic scan\n",root,err)
			continue
		}
		go func(h syscall.Handle,root string){
			defer syscall.CloseHandle(h)
			buf:=make([]byte,64*1024)
			for {
				var n uint32
				err:=syscall.ReadDirectoryChanges(h,&buf[0],uint32(len(buf)),true,syscall.FILE_NOTIFY_CHANGE_FILE_NAME|syscall.FILE_NOTIFY_CHANGE_DIR_NAME|syscall.FILE_NOTIFY_CHANGE_SIZE|syscall.FILE_NOTIFY_CHANGE_LAST_WRITE,&n,nil,0)
				if err!=nil{
					fmt.Fprintf(os.Stderr,"Watcher stopped: %v; using periodic scan\n",err)
					events.add(nil,true,true)
					return
				}
				if n==0||n>uint32(len(buf)){events.add(nil,true,false);continue}
				names,ok:=decodeWatchNames(buf[:n])
				if !ok{events.add(nil,true,false);continue}
				paths:=make([]string,0,len(names))
				for _,name:=range names {
					if !filepath.IsLocal(name)||name=="." {ok=false;break}
					p:=filepath.Join(root,name)
					if !within(root,p)||p==root{ok=false;break}
					paths=append(paths,p)
				}
				events.add(paths,!ok,false)
			}
		}(h,root)
	}
	return "ReadDirectoryChangesW path updates + periodic reconciliation",healthy
}
