// Package jsbridge carries commands and events between Go and a moejs guest.
package jsbridge

import (
	"errors"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

// Invoke returns when the JS export returns, not when the command completes.
// onComplete runs on the event loop; the JS value must be decoded there.
func Invoke(loop *eventloop.Loop, call moejs.Value, data []byte, done <-chan struct{}, onComplete func(*moejs.Runtime, moejs.Value) error, onInvalid func(error)) error {
	executed := make(chan error, 1)
	if !loop.RunOnLoop(func(rt *moejs.Runtime) {
		raw, err := rt.ParseJSON(data)
		if err == nil {
			_, err = rt.CallFunction(call, moejs.Undefined(), raw, completion(rt, onComplete, onInvalid))
		}
		executed <- err
	}) {
		return errors.New("embedded loop is closed")
	}
	select {
	case err := <-executed:
		return err
	case <-done:
		return errors.New("embedded loop is closed")
	}
}

func completion(rt *moejs.Runtime, onComplete func(*moejs.Runtime, moejs.Value) error, onInvalid func(error)) moejs.Value {
	completed := false // the callback only runs on the event loop
	return rt.Function("complete", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		invalid := func() (moejs.Value, error) {
			err := errors.New("invalid embedded command completion")
			onInvalid(err)
			return moejs.Undefined(), err
		}
		if completed || len(args) != 1 || !args[0].IsObject() {
			return invalid()
		}
		completed = true
		if err := onComplete(rt, args[0]); err != nil {
			return invalid()
		}
		return moejs.Undefined(), nil
	})
}

// EventHandler delivers unsolicited events synchronously on the guest loop
// so the application observes them in emission order.
func EventHandler(onEvent func(string) error, onInvalid func()) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) != 1 {
			return moejs.Undefined(), errors.New("invalid host argument count")
		}
		if !args[0].IsString() {
			return moejs.Undefined(), errors.New("expected host string argument")
		}
		data := args[0].String()
		if len(data) > 8<<20 || onEvent(data) != nil {
			onInvalid()
			return moejs.Undefined(), errors.New("invalid engine frame")
		}
		return moejs.Undefined(), nil
	}
}

// StringArgs adapts a native host function with a fixed number of string arguments.
func StringArgs(n int, fn func([]string) (moejs.Value, error)) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) != n {
			return moejs.Undefined(), errors.New("invalid host argument count")
		}
		a := make([]string, n)
		for i, v := range args {
			if !v.IsString() {
				return moejs.Undefined(), errors.New("expected host string argument")
			}
			a[i] = v.String()
		}
		return fn(a)
	}
}
