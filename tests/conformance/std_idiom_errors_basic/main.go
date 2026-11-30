package main

import (
	"errors"
	"fmt"
)

func main() {
	e := errors.New("boom")
	w := fmt.Errorf("wrap: %w", e)
	fmt.Println(e, w, errors.Is(w, e), errors.Unwrap(w) == e)
}
