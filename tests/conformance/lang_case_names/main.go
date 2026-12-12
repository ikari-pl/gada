// Go names that differ only in case are fine in GADA as long as they
// never meet in one Ada scope: Ada identifiers are case-insensitive, so
// the compiler rejects only names that would (lang_case_collision).
// Here a type and a local, an exported function and a local, and two
// spellings of one word in sibling scopes all keep their Go meaning.
package main

import "fmt"

type Point struct{ X, Y int }

func Total(a, b int) int { return a + b }

func mid(a, b Point) Point {
	return Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
}

func scale() int {
	point := 3 // a local spelled like the type Point, which this function never uses
	total := point * 4
	return total
}

func main() {
	m := mid(Point{X: 0, Y: 0}, Point{X: 4, Y: 8})
	fmt.Println(m.X, m.Y)
	fmt.Println(Total(2, 3), scale())
	for i := 0; i < 2; i++ {
		userID := i + 10
		fmt.Println("id", userID)
	}
	if m.X > 0 {
		userId := m.Y * 100
		fmt.Println("Id", userId)
	}
}
