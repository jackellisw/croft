package engine_test

import (
	"fmt"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

func TestPageAnswer(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		answer string
		status int
		want   string
		bad    bool
	}{
		"a page":              {`{"type":"data","nodes":[{"type":"data","data":[{"user":1},"sam"]},null,{"type":"skip"},{"type":"data","data":[{"on":1,"list":2,"none":-1,"same":2},true,[3,3],7]}]}`, 200, "map[list:[7 7] none:<nil> on:true same:[7 7] user:sam]", false},
		"a page that failed":  {`{"type":"data","nodes":[{"type":"error","error":{"message":"no"}}]}`, 200, "<nil>", true},
		"a form that worked":  {`{"type":"success","status":200,"data":"[{\"key\":1},\"abc\"]"}`, 200, "map[key:abc]", false},
		"a form with no data": {`{"type":"success","status":204}`, 204, "<nil>", false},
		"another page":        {`{"type":"redirect","status":303,"location":"/arr"}`, 200, "<nil>", false},
		"a no":                {`{"type":"failure","status":409,"data":"[{\"error\":1},\"busy\"]"}`, 409, "map[error:busy]", false},
		"a no as a yes":       {`{"type":"failure","status":200,"data":""}`, 400, "<nil>", false},
		"a yes as a no":       {`{"type":"success","status":500,"data":""}`, 200, "<nil>", false},
		"a date":              {`{"type":"success","status":200,"data":"[{\"at\":1},[\"Date\",\"2026\"]]"}`, 200, "map[at:<nil>]", false},
		"a value in itself":   {`{"type":"success","status":200,"data":"[{\"me\":0}]"}`, 200, "<nil>", true},
		"a value too far":     {`{"type":"success","status":200,"data":"[{\"me\":9}]"}`, 200, "<nil>", true},
		"no page at all":      {`{"message":"hello"}`, 0, "<nil>", true},
		"no JSON":             {`<html>`, 0, "<nil>", true},
	} {
		status, said, err := engine.PageAnswer([]byte(tt.answer))
		if status != tt.status || fmt.Sprint(said) != tt.want || (err != nil) != tt.bad {
			t.Errorf("%s: got %d, %v and %v", name, status, said, err)
		}
	}
}

func TestPageForm(t *testing.T) {
	t.Parallel()
	got, err := engine.PageForm([]byte(`{"name":"a b","on":true,"off":false,"none":null,"days":12345678901,"list":[{"id":1}]}`))
	if want := "days=12345678901&list=%5B%7B%22id%22%3A1%7D%5D&name=a+b&none=&on=on"; err != nil || string(got) != want {
		t.Errorf("got %s and %v", got, err)
	}
	if got, err := engine.PageForm(nil); err != nil || len(got) != 0 {
		t.Errorf("an empty form is %q and %v", got, err)
	}
	if _, err := engine.PageForm([]byte(`[1]`)); err == nil {
		t.Error("a list isn't a form")
	}
}
