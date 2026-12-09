package web

import "embed"

//go:embed phone/* desktop/*
var Files embed.FS
