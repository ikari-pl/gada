// A deferred call that panics after the function's return statement
// ran, recovered by an earlier-registered deferred call of the same
// function: the function returns the values its return statement set.
// A panic before the return yields the zero values.
package main

import "fmt"

type P struct{ X int }

func rescue() { recover() }
func bad()    { panic("late") }

func one(early bool) int {
	defer rescue()
	defer bad()
	if early {
		panic("early")
	}
	return 3
}

func str(early bool) string {
	defer rescue()
	defer bad()
	if early {
		panic("early")
	}
	return "kept"
}

func pair(early bool) (int, int) {
	defer rescue()
	defer bad()
	if early {
		panic("early")
	}
	return 4, 5
}

func pt(early bool) P {
	defer rescue()
	defer bad()
	if early {
		panic("early")
	}
	return P{X: 6}
}

func main() {
	fmt.Println(one(false), one(true))
	fmt.Println(str(false), str(true)+"|")
	a, b := pair(false)
	c, d := pair(true)
	fmt.Println(a, b, c, d)
	fmt.Println(pt(false).X, pt(true).X)
}
