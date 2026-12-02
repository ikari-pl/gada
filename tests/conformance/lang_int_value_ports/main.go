// lang_int_value_ports: Go int values beyond 32 bits cross the stdlib
// boundary unchanged. strconv.Itoa/Atoi and json.Marshal of integer
// struct fields carry values, not indices, so they must not narrow a
// 64-bit int to Ada Integer (which raised, or turned Atoi's success
// into a range error).
package main

import (
	"encoding/json"
	"fmt"
	"strconv"
)

type Rec struct {
	Big   int
	Small int8
	Neg   int64
	U     uint64
	W     uint32
}

func main() {
	fmt.Println(strconv.Itoa(1 << 40))
	fmt.Println(strconv.Itoa(-9223372036854775807 - 1))

	n, err := strconv.Atoi("5000000000")
	if err == nil {
		fmt.Println(n)
	} else {
		fmt.Println("err")
	}
	n, err = strconv.Atoi("-9223372036854775808")
	if err == nil {
		fmt.Println(n)
	}
	n, err = strconv.Atoi("9223372036854775808")
	if err != nil {
		fmt.Println("range", n)
	}

	r := Rec{Big: 1 << 40, Small: -5, Neg: -9223372036854775807 - 1, U: 1<<64 - 1, W: 4294967295}
	b, err := json.Marshal(r)
	if err != nil {
		fmt.Println("marshal err")
		return
	}
	fmt.Println(string(b))
	var q Rec
	err = json.Unmarshal([]byte(`{"Big":5000000000,"Small":7,"Neg":-3,"U":18446744073709551615,"W":1}`), &q)
	if err != nil {
		fmt.Println("unmarshal err")
	}
	fmt.Println(q.Big, q.Small, q.Neg, q.W)
}
