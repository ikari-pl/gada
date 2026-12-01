// Scalar byte/uint8 values outside []byte storage: a counting loop over
// a uint8, unary minus and complement on uint8 (both wrap modulo 256),
// shifts, conversions, and printing a byte as a number. Known failure
// until the numeric-types sub-item "byte/uint8 as Uint8 outside []byte
// storage" lands (roadmap/09-language-completeness.md).
package main

import "fmt"

func main() {
	total := 0
	for i := uint8(250); i < 255; i++ {
		total += int(i)
	}
	fmt.Println(total)

	var b uint8 = 3
	fmt.Println(int(-b), int(^b))
	fmt.Println(int(b<<7), int(b>>1))

	var c byte = 'A'
	fmt.Println(c, c+1)
	fmt.Println(b)
}
