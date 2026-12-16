package main

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"java.lang.OutOfMemoryError: Java heap space":                                                          "oom",
		"Error occurred during initialization of VM\nCould not reserve enough space for 8388608KB object heap": "mem-too-big",
		"GLFW error 65542: WGL: The driver does not appear to support OpenGL":                                  "no-gl",
		"at net.irisshaders.iris.pipeline":                                                                     "shader",
		"java.util.zip.ZipException: zip END header not found":                                                 "corrupt",
		"EXCEPTION_ACCESS_VIOLATION (0xc0000005)\nProblematic frame:\nC  [atio6axx.dll+0x1234]":                "driver",
		"Mixin apply failed modmenu.mixins.json:MixinX from mod modmenu":                                       "mod",
		"something else": "unknown",
	}
	for in, want := range cases {
		if got := classify(strings.ToLower(in), 1).Kind; got != want {
			t.Errorf("%q → %s, want %s", in, got, want)
		}
	}
	if classify("", -1073741819).Kind != "driver" {
		t.Error("code")
	}
}
