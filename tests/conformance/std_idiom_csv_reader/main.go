package main

import (
	"encoding/csv"
	"fmt"
	"strings"
)

func main() {
	r := csv.NewReader(strings.NewReader("a,b\nc,d\n"))
	recs, err := r.ReadAll()
	fmt.Println(len(recs), err)
}
