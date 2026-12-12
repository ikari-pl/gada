// lang_defined_int: defined types over the sized and unsigned integer
// kinds compute at their underlying width. GADA rejects them at
// `gada build` until they are lowered (KNOWN_FAILURES lang:numeric):
// before that, a constant initialiser declared the variable as Go int,
// which wraps at 64 bits and is signed, so the output was silently
// wrong.
package main

import "fmt"

type Big uint64
type Celsius int16
type Level byte

func main() {
	var b Big = 1
	b -= 2
	fmt.Println(b)
	var c Celsius = 30000
	c += c
	fmt.Println(c)
	var l Level = 250
	l += 10
	fmt.Println(l)
}
