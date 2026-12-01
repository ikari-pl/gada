package emit

import (
	"fmt"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// emitConvert lowers a Go numeric conversion T(x) (ADR-0012 decision
// 4). Integer conversions never raise:
//
//	to an unsigned kind U:   U'Mod (X)              -- keeps the low bits
//	to a signed kind S:      To_S (US'Mod (X))      -- two's-complement read
//	same kind:               X
//	to byte (Character):     Character'Val (Uint8'Mod (X))
//	from byte:               the operand is Character'Pos (X)
//	to float64:              Long_Float (X)
//
// 'Mod accepts an operand of any integer type and reduces it modulo the
// target's modulus, which is exactly Go's truncation. float→integer is
// the float32 sub-item's (ADR-0012 leaves its semantics open).
func (e *emitter) emitConvert(c *ir.Convert) string {
	x := e.emitExpr(c.X)
	if _, ok := c.X.(*ir.BinOp); ok {
		x = "(" + x + ")"
	}
	switch c.From.(type) {
	case *ir.ByteType:
		x = "Character'Pos (" + x + ")"
	case *ir.Float64Type:
		if _, toFloat := c.To.(*ir.Float64Type); !toFloat {
			e.fail(fmt.Errorf("emit: conversion from float64 to %s is not supported yet (roadmap/09-language-completeness.md, float32 sub-item)", c.To.NodeKind()))
			return ""
		}
		return x
	}
	switch to := c.To.(type) {
	case *ir.Float64Type:
		return "Long_Float (" + x + ")"
	case *ir.ByteType:
		if _, same := c.From.(*ir.ByteType); same {
			return e.emitExpr(c.X)
		}
		return "Character'Val (" + intsUnit + ".Uint8'Mod (" + x + "))"
	case *ir.IntType:
		name := intsName(to)
		if from, ok := c.From.(*ir.IntType); ok && intsName(from) == name {
			return x
		}
		if u, signed := unsignedOf[name]; signed {
			return intsUnit + ".To_" + name + " (" + intsUnit + "." + u + "'Mod (" + x + "))"
		}
		return intsUnit + "." + name + "'Mod (" + x + ")"
	}
	e.fail(fmt.Errorf("emit: conversion to %s is not supported", c.To.NodeKind()))
	return ""
}

// minIntLits are the most negative values of the fixed-width signed
// kinds. Their magnitude is outside the kind, so `-N` (unary minus on
// the literal N) would raise; emitLit spells them `(-(N-1) - 1)`, which
// is exact in that kind and in every wider one.
var minIntLits = map[string]string{
	"-128":                 "(-127 - 1)",
	"-32768":               "(-32767 - 1)",
	"-2147483648":          "(-2147483647 - 1)",
	"-9223372036854775808": "(-9223372036854775807 - 1)",
}
