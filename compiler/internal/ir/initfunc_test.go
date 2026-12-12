package ir

import "testing"

func TestInitFuncName(t *testing.T) {
	t.Parallel()
	if got := InitFuncName(2); got != "gada·Init_2" {
		t.Fatalf("InitFuncName(2) = %q", got)
	}
	if !(&Function{Name: InitFuncName(1)}).IsInitFunc() {
		t.Fatal("hidden init name not recognised")
	}
	for _, fn := range []*Function{
		{Name: "init"},
		{Name: "gada_Init_1"},
		{Name: InitFuncName(1), Receiver: &Receiver{Type: "T"}},
	} {
		if fn.IsInitFunc() {
			t.Errorf("%+v recognised as an init func", fn)
		}
	}
}
