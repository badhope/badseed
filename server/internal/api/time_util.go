package api

import "time"

func nowUnix() int64     { return time.Now().Unix() }
func nowUnixNano() int64 { return time.Now().UnixNano() }
