//go:build js && wasm

package main

import (
	"fmt"
	"syscall/js"
)

// wrapSyncMethod 将纯 Go 桥接方法封装为带 panic 兜底保护的同步 JS 函数，确保绝不崩溃 WASM 运行时。
func wrapSyncMethod(name string, arity int, fn func(args []js.Value) string) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) (ret any) {
		defer func() {
			if r := recover(); r != nil {
				ret = marshalErr(fmt.Sprintf("%s panic recovered: %v", name, r))
			}
		}()
		if len(args) < arity {
			return marshalErr(fmt.Sprintf("%s expects %d argument(s), got %d", name, arity, len(args)))
		}
		return fn(args)
	})
}

func argString(args []js.Value, idx int) string {
	if idx < 0 || idx >= len(args) {
		return ""
	}
	v := args[idx]
	if v.IsUndefined() || v.IsNull() {
		return ""
	}
	return v.String()
}

func main() {
	bridge := NewBridge()

	api := js.Global().Get("Object").New()
	api.Set("version", "1.0.0")
	api.Set("ready", true)

	api.Set("loadCapsule", wrapSyncMethod("loadCapsule", 1, func(args []js.Value) string {
		return bridge.LoadCapsule(argString(args, 0))
	}))
	api.Set("getDAG", wrapSyncMethod("getDAG", 1, func(args []js.Value) string {
		return bridge.GetDAG(argString(args, 0))
	}))
	api.Set("diffFS", wrapSyncMethod("diffFS", 3, func(args []js.Value) string {
		return bridge.DiffFS(argString(args, 0), argString(args, 1), argString(args, 2))
	}))
	api.Set("analyzeKVCache", wrapSyncMethod("analyzeKVCache", 3, func(args []js.Value) string {
		return bridge.AnalyzeKVCache(argString(args, 0), argString(args, 1), argString(args, 2))
	}))
	api.Set("compileContext", wrapSyncMethod("compileContext", 4, func(args []js.Value) string {
		return bridge.CompileContext(argString(args, 0), argString(args, 1), argString(args, 2), argString(args, 3))
	}))
	api.Set("runCausalBisect", wrapSyncMethod("runCausalBisect", 2, func(args []js.Value) string {
		return bridge.RunCausalBisect(argString(args, 0), argString(args, 1))
	}))
	api.Set("forkBranch", wrapSyncMethod("forkBranch", 4, func(args []js.Value) string {
		return bridge.ForkBranch(argString(args, 0), argString(args, 1), argString(args, 2), argString(args, 3))
	}))

	js.Global().Set("ChronoDAG", api)

	// 保持 Go WASM 事件循环常驻，供前端同步调用 window.ChronoDAG.*
	select {}
}
