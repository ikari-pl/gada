package main

import (
	"encoding/json"
	"fmt"
)

type P struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func main() {
	out, err := json.Marshal(P{Name: "ada", Age: 3})
	var q P
	err2 := json.Unmarshal([]byte(`{"name":"go","age":9}`), &q)
	fmt.Println(string(out), err, q.Name, q.Age, err2)
}
