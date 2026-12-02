/*
 * gc_register_probe.c - hold pointers only in callee-saved registers
 * across a context switch (Context_Suite, "registers" test).
 *
 * The Ada runtime and tests are built at -O0, where every variable lives
 * in memory, so an Ada test cannot show that registers are scanned. The
 * harness compiles this file at -O2: nine pointers live across fn () fill
 * every general callee-saved register (ten on aarch64, six on x86-64,
 * where the rest are spilled), and the caller passes them in disguised
 * form so no other copy exists on the stack.
 *
 * One pointer is not enough: a single-pointer version of this test passed
 * on aarch64 macOS and x86-64 Linux with the spill in gada_gc_switch
 * removed (switch_inner pushes some registers for its own use).
 */
#include <stdint.h>

/* Register the calling thread with libgc behind the runtime's back, as a
   foreign library would: the runtime must pick it up on its first switch
   (Context_Suite). Declarations as in gada_core_memory_roots.c. */
struct GC_stack_base {
    void *mem_base;
};
extern int GC_get_stack_base(struct GC_stack_base *);
extern int GC_register_my_thread(const struct GC_stack_base *);

void gada_probe_register_with_libgc(void)
{
    struct GC_stack_base sb;

    GC_get_stack_base(&sb);
    GC_register_my_thread(&sb);
}

#define EACH(X) X(0) X(1) X(2) X(3) X(4) X(5) X(6) X(7) X(8)

__attribute__((noinline)) void
gada_probe_hold_in_registers(uintptr_t *hidden, void (*fn)(void))
{
#define LOAD(i) uintptr_t p##i = ~hidden[i]; __asm__ volatile("" : "+r"(p##i));
#define KEEP(i) __asm__ volatile("" : "+r"(p##i)); hidden[i] = ~p##i;
    EACH(LOAD)
    fn();
    EACH(KEEP)
}
