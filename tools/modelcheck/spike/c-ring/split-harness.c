#include <pthread.h>
#include <assert.h>
#include <stdint.h>
void bump(void); uint32_t get(void);
static void *t(void *a) { bump(); return 0; }
int main(void) { pthread_t a, b; pthread_create(&a, 0, t, 0); pthread_create(&b, 0, t, 0);
  pthread_join(a, 0); pthread_join(b, 0); assert(get() == 2); return 0; }
