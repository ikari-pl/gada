/*
 * gc_register_probe.c - hold a pointer only in a callee-saved register
 * across a context switch (Context_Suite, "register" test).
 *
 * The Ada runtime and tests are built at -O0, where every variable lives
 * in memory, so an Ada test cannot show that registers are scanned. The
 * harness compiles this file at -O2: p is live across fn (), so it sits
 * in a callee-saved register, and the caller passes it in disguised form
 * so no other copy exists on the stack.
 */
#include <stdint.h>

__attribute__((noinline)) uintptr_t
gada_probe_hold_in_register(uintptr_t disguised, void (*fn)(void))
{
    uintptr_t p = ~disguised;

    __asm__ volatile("" : "+r"(p), "+r"(disguised)); /* p is opaque */
    fn();
    __asm__ volatile("" : "+r"(p));
    return ~p;
}
