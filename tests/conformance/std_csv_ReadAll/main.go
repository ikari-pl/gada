package main

import (
	"encoding/csv"
	"fmt"
	"strings"
)

func main() {
	x := csv.NewReader(strings.NewReader("a,b\nc,d\n"))
	recs, err := x.ReadAll()
	if err == nil {
		fmt.Println(len(recs))
	}
}
