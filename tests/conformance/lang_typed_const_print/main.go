// lang_typed_const_print: typed constants of the sized and unsigned
// kinds fold to literals; printed directly they keep their own kind,
// so a value outside Go int's range (uint64 above MaxInt64) prints as
// Go prints it.
package main

import "fmt"

const big uint64 = 1<<64 - 1

const (
	u32 uint32 = 4294967295
	i8  int8   = -128
	r   rune   = 'é'
)

func main() {
	const cu uint64 = 1<<63 + 5
	fmt.Println(big, cu)
	fmt.Println(uint64(18446744073709551615), uint(1<<64-1), uintptr(1<<63))
	fmt.Println(u32, i8, r, int64(-9223372036854775808))
	fmt.Println(big/3, cu%10)
}
