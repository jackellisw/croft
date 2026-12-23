// Package packs holds the description of every app Croft knows.
package packs

import (
	"embed"
	"reflect"
	"sync"

	"github.com/jackellisw/croft/internal/pack"
)

// FS holds one folder per app, each with a pack.yaml, and the usenet services
// and scrapers that Croft knows.
//
//go:embed */pack.yaml usenet.yaml scrapers.yaml
var FS embed.FS

// The files are a part of the program, so reading them once is enough. That takes
// a tenth of a second or more, and every page needs them.
var (
	all   = sync.OnceValues(func() ([]pack.Pack, error) { return pack.Load(FS) })
	known = sync.OnceValues(func() (pack.Known, error) { return pack.LoadKnown(FS) })
)

// All returns every pack. The caller can change what it gets.
func All() ([]pack.Pack, error) {
	list, err := all()
	return own(list), err
}

// Known returns the services whose address Croft knows. The caller can change what it gets.
func Known() (pack.Known, error) {
	list, err := known()
	return own(list), err
}

// own returns a copy that shares nothing with v.
func own[T any](v T) T {
	to := reflect.New(reflect.TypeFor[T]()).Elem()
	copyTo(to, reflect.ValueOf(&v).Elem())
	return to.Interface().(T)
}

func copyTo(to, from reflect.Value) {
	to.Set(from)
	switch from.Kind() {
	case reflect.Struct:
		for i := range from.NumField() {
			copyTo(to.Field(i), from.Field(i))
		}
	case reflect.Pointer, reflect.Interface:
		if from.IsNil() {
			return
		}
		inner := reflect.New(from.Elem().Type())
		copyTo(inner.Elem(), from.Elem())
		if from.Kind() == reflect.Interface {
			inner = inner.Elem()
		}
		to.Set(inner)
	case reflect.Slice:
		if from.IsNil() {
			return
		}
		to.Set(reflect.MakeSlice(from.Type(), from.Len(), from.Len()))
		for i := range from.Len() {
			copyTo(to.Index(i), from.Index(i))
		}
	case reflect.Map:
		if from.IsNil() {
			return
		}
		to.Set(reflect.MakeMapWithSize(from.Type(), from.Len()))
		for key, value := range from.Seq2() {
			inner := reflect.New(from.Type().Elem()).Elem()
			copyTo(inner, value)
			to.SetMapIndex(key, inner)
		}
	default: // The rest has nothing to share.
	}
}
