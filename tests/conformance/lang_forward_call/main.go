// A function may call another declared later in the file.
package main

import "fmt"

func g() int { return h() + 1 }

func h() int { return 2 }

func main() {
	fmt.Println(g())
}
