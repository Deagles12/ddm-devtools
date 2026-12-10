//go:build !windows

package main

func startRootWatchers(_ []string,_ *watchQueue)(string,bool){return "periodic metadata polling",false}
