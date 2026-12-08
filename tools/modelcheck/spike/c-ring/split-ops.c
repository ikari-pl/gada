/* stand-in for "foreign-language" ring ops: no pthread, no assert, only atomics */
#include <stdatomic.h>
#include <stdint.h>
_Atomic uint32_t cnt;
void bump(void) {
#ifdef RACY
  uint32_t v = atomic_load_explicit(&cnt, memory_order_relaxed);
  atomic_store_explicit(&cnt, v + 1, memory_order_relaxed);
#else
  atomic_fetch_add_explicit(&cnt, 1, memory_order_relaxed);
#endif
}
uint32_t get(void) { return atomic_load(&cnt); }
