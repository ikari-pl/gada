// Conversions between integer kinds truncate or sign-extend and never
// panic; integer to float64 converts exactly for these values (ADR-0012 decision 4).
package main

import "fmt"

func main() {
	big := 300
	neg := -129
	wide := 70000
	fmt.Println(int8(big), int8(neg), int(uint8(neg)), int16(wide), uint16(neg))
	var i64 int64 = -1
	fmt.Println(uint64(i64), uint32(i64), int32(i64), uint(i64))
	var u64 uint64 = 18446744073709551615
	fmt.Println(int64(u64), int(u64), int8(u64), uint16(u64))
	var u32 uint32 = 4294967295
	fmt.Println(int32(u32), int64(u32), int(u32))
	var i8 int8 = -5
	fmt.Println(int64(i8), int(uint8(i8)), uint64(i8), int(i8))
	n := 7
	if float64(n)/2 == 3.5 && float64(i64) == -1 && float64(u32) == 4294967295 {
		fmt.Println("float64 conversions ok")
	}
	bs := []byte("Az")
	fmt.Println(int(bs[0]), uint32(bs[1])<<8, int8(bs[1]))
	bs[0] = byte(big)
	fmt.Println(int(bs[0]))
	var p uintptr = uintptr(n)
	fmt.Println(p, int(p))
}
