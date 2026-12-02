// lang_named_result_shadow: `return x` stores x in the function's
// named results even when an inner block declares a variable with a
// result's name. Regression: the store lowered to `X := X;` inside the
// inner block, so the function returned the stale outer result.
package main

import "fmt"

func cleanup() { fmt.Println("cleanup") }

func check(v int) int {
	if v < 0 {
		return -v
	}
	return 0
}

// The `if code := f(); code != 0 { return code }` idiom with a defer.
func run(v int) (code int) {
	defer cleanup()
	if code := check(v); code != 0 {
		return code
	}
	return 0
}

// A deferred literal that reads the result after the shadowed return.
func report(v int) (code int) {
	defer func() { fmt.Println("exit code", code) }()
	if code := check(v); code != 0 {
		return code
	}
	return 0
}

// A define in a loop body.
func loop() (n int) {
	defer func() { n += 1 }()
	for i := 0; i < 3; i++ {
		n := i * 100
		if i == 2 {
			return n
		}
	}
	return 0
}

// A string result wrapped by the deferred literal.
func wrap() (err string) {
	defer func() {
		if err != "" {
			err = "wrapped: " + err
		}
	}()
	if true {
		err := "inner"
		return err
	}
	return ""
}

// A range variable named like the result.
func last(xs []int) (x int) {
	defer cleanup()
	for _, x := range xs {
		if x > 10 {
			return x
		}
	}
	return -1
}

// Multiple named results (out parameters).
func pair() (a, b int) {
	defer cleanup()
	if true {
		a := 3
		return a, 4
	}
	return 0, 0
}

func two() (int, int) { return 7, 8 }

func pairCall() (a, b int) {
	defer cleanup()
	if a := 1; a > 0 {
		return two()
	}
	return 0, 0
}

// Without a defer.
func plain() (n int) {
	if n := 9; n > 0 {
		return n
	}
	return 0
}

func main() {
	fmt.Println(run(-5))
	fmt.Println(run(3))
	fmt.Println(report(-2))
	fmt.Println(loop())
	fmt.Println(wrap())
	fmt.Println(last([]int{1, 20, 30}))
	fmt.Println(pair())
	fmt.Println(pairCall())
	fmt.Println(plain())
}
