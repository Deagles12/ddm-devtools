package main

import (
	"path/filepath"
	"testing"
)

func TestAssetAuditLocalExternalAndInvalid(t *testing.T){
	r:=t.TempDir()
	put(t,filepath.Join(r,"models","car.p3d"),"fixture")
	put(t,filepath.Join(r,"textures","car.paa"),"fixture")
	put(t,filepath.Join(r,"config.cpp"),"model = \"MyMod\\models\\car.p3d\";\ntexture = \"mymod/textures/CAR.paa\";\nmissing = \"MyMod/textures/missing.paa\";\nexternal = \"DZ/vehicles/car.p3d\";\nunsafe = \"MyMod/../secret.paa\";\n// commented = \"MyMod/no.paa\";")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.assetAudit(Args{Path:r,Prefix:"MyMod"})
	if err!=nil||v["resolved_local"]!=2||v["not_found_local"]!=1||v["external_or_unqualified"]!=1||v["invalid_paths"]!=1{t.Fatal(v,err)}
	if _,err=e.assetAudit(Args{Path:r,Prefix:"../bad"});err==nil{t.Fatal("bad prefix accepted")}
	if _,err=e.assetAudit(Args{Path:t.TempDir(),Prefix:"MyMod"});err==nil{t.Fatal("outside root accepted")}
}
func TestAssetAuditExactPrefixBoundary(t *testing.T){
	r:=t.TempDir()
	put(t,filepath.Join(r,"config.cpp"),"a = \"MyMod2/foo.p3d\"; b = \"MyMod/foo.p3d\";")
	e,err:=newEngine([]string{r});if err!=nil{t.Fatal(err)}
	v,err:=e.assetAudit(Args{Path:r,Prefix:"MyMod"})
	if err!=nil||v["local_references"]!=1||v["external_or_unqualified"]!=1{t.Fatal(v,err)}
}
