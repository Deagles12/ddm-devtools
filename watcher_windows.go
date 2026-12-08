package main

import (
 "fmt"
 "os"
 "syscall"
)

func startRootWatchers(roots []string,events chan<- struct{})string{
 for _,root:=range roots{
  name,err:=syscall.UTF16PtrFromString(root);if err!=nil{continue}
  // FILE_LIST_DIRECTORY (1); directory handles require BACKUP_SEMANTICS.
  h,err:=syscall.CreateFile(name,1,syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,nil,syscall.OPEN_EXISTING,syscall.FILE_FLAG_BACKUP_SEMANTICS,0)
  if err!=nil{fmt.Fprintf(os.Stderr,"Watcher unavailable for %s: %v; using periodic scan\n",root,err);continue}
  go func(h syscall.Handle){
   defer syscall.CloseHandle(h)
   buf:=make([]byte,64*1024)
   for{
    var n uint32
    err:=syscall.ReadDirectoryChanges(h,&buf[0],uint32(len(buf)),true,syscall.FILE_NOTIFY_CHANGE_FILE_NAME|syscall.FILE_NOTIFY_CHANGE_DIR_NAME|syscall.FILE_NOTIFY_CHANGE_SIZE|syscall.FILE_NOTIFY_CHANGE_LAST_WRITE,&n,nil,0)
    if err!=nil{fmt.Fprintf(os.Stderr,"Watcher stopped: %v; using periodic scan\n",err);return}
    // Also invalidate on buffer overflow (n==0). No event path is trusted.
    select{case events<-struct{}{}:default:}
   }
  }(h)
 }
 return "ReadDirectoryChangesW + periodic fallback"
}
