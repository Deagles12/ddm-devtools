//go:build !windows

package main

func startRootWatchers(_ []string,_ chan<- struct{})string{return "periodic metadata polling"}
