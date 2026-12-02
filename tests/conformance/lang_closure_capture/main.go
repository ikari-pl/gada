// Non-escaping function literals are nested subprograms that capture
// the enclosing variables by reference: call-only locals mutating
// captured variables, parameters and results, a literal nested in a
// literal, enclosing parameters, shadowing, immediate calls (also in a
// loop, an if-init and a goroutine-spawning body), `var f = func…`, and
// literals declared after the head of the body.
package main

import "fmt"

func sumTo(n int) int {
	total := 0
	add := func(k int) {
		total += k
	}
	for i := 1; i <= n; i++ {
		add(i)
	}
	return total
}

func scale(factor int) int {
	mul := func(x int) int { return x * factor }
	return mul(7)
}

func helper() (res int) {
	fmt.Println("helper start")
	k := 3
	h := func() { res = k * 2 }
	h()
	return res + 1
}

func withRange() int {
	total := 0
	for _, v := range []int{1, 2, 3} {
		func(x int) { total += x * v }(2)
	}
	return total
}

func nested() int {
	a := 1
	f := func(b int) int {
		g := func(c int) int { return a + b + c }
		return g(10)
	}
	return f(100)
}

func worker(ch chan int) { ch <- 7 }

func main() {
	n := 0
	inc := func() { n++ }
	inc()
	inc()
	fmt.Println(n)

	add := func(a, b int) int { return a + b }
	fmt.Println(add(2, 3))

	msg := "hello"
	greet := func(who string) string { return msg + ", " + who }
	fmt.Println(greet("gada"))
	msg = "bye"
	fmt.Println(greet("go"))

	outer := 10
	twice := func() int {
		bump := func() { outer++ }
		bump()
		bump()
		return outer
	}
	fmt.Println(twice(), outer)

	fmt.Println(func(x int) int { return x * x }(9))
	func() {
		n += 100
	}()
	fmt.Println(n)

	x := 1
	if x > 0 {
		x := 50
		show := func() { fmt.Println("inner", x) }
		show()
	}
	fmt.Println("outer", x)

	fmt.Println(sumTo(4), scale(6))

	count := 0
	for i := 0; i < 3; i++ {
		func() { count += i }()
	}
	fmt.Println(count)

	q, r := func(a, b int) (int, int) { return a / b, a % b }(17, 5)
	fmt.Println(q, r)

	fmt.Println(helper(), withRange(), nested())

	var sq = func(v int) int { return v * v }
	fmt.Println(sq(5))

	s := "abc"
	app := func(t string) { s = s + t }
	app("d")
	app("e")
	fmt.Println(s)

	if v := func() int { return 4 }(); v > 3 {
		fmt.Println("big", v)
	}

	ch := make(chan int)
	func() { go worker(ch) }()
	got := <-ch
	fmt.Println(got)
}
