/*
 * gada_async_futex.c - sleep until a 32-bit word changes.
 *
 * A scheduler worker with nothing to run sleeps on a word of its own
 * (ADR-0014, item 4), and the scheduler's short locks sleep the same
 * way when contended. The kernel compares the word with the value the
 * caller expects and puts the thread to sleep only if they are equal,
 * in one step, so a wake-up that arrives between the caller's check
 * and its sleep is not lost.
 *
 *   Linux   futex(2)
 *   macOS   os_sync_wait_on_address (14.4 and later)
 *   other   a table of mutexes and condition variables, below
 *
 * The portable version is compiled everywhere, under its own names, so
 * that the test suite exercises it on every platform and not only on
 * one nobody runs CI on.
 */

#include <pthread.h>
#include <stdint.h>
#include <time.h>

#if defined(__linux__)
#include <linux/futex.h>
#include <sys/syscall.h>
#include <unistd.h>
#define GADA_FUTEX_LINUX 1
#elif defined(__APPLE__)
#include <Availability.h>
#if __MAC_OS_X_VERSION_MIN_REQUIRED >= 140400
#define GADA_FUTEX_DARWIN 1
/* From <os/os_sync_wait_on_address.h>, which GCC cannot parse. */
extern int os_sync_wait_on_address(void *addr, uint64_t value, size_t size,
                                   uint32_t flags);
extern int os_sync_wait_on_address_with_timeout(void *addr, uint64_t value,
                                                size_t size, uint32_t flags,
                                                uint32_t clockid,
                                                uint64_t timeout_ns);
extern int os_sync_wake_by_address_any(void *addr, size_t size,
                                       uint32_t flags);
extern int os_sync_wake_by_address_all(void *addr, size_t size,
                                       uint32_t flags);
#define GADA_OS_CLOCK_MACH_ABSOLUTE_TIME 32
#endif
#endif

/* ---- Portable version ------------------------------------------------ */

/* Waiters on one word share a bucket with waiters on some others; a
   wake-up wakes the whole bucket and each waiter looks at its word
   again. */
#define GADA_FUTEX_BUCKETS 64

static struct {
    pthread_mutex_t lock;
    pthread_cond_t changed;
} gada_futex_table[GADA_FUTEX_BUCKETS] = {
    [0 ... GADA_FUTEX_BUCKETS - 1] = {PTHREAD_MUTEX_INITIALIZER,
                                      PTHREAD_COND_INITIALIZER}};

static unsigned gada_futex_bucket(const uint32_t *addr)
{
    return (unsigned)(((uintptr_t)addr >> 4) % GADA_FUTEX_BUCKETS);
}

/* Moves *t forward by ns nanoseconds (ns >= 0). Separate so that the
   carry can be tested without waiting for the clock to be near a
   second boundary. */
void gada_futex_add_ns(struct timespec *t, int64_t ns)
{
    t->tv_sec += ns / 1000000000LL;
    t->tv_nsec += ns % 1000000000LL;
    if (t->tv_nsec >= 1000000000L) {
        t->tv_sec += 1;
        t->tv_nsec -= 1000000000L;
    }
}

void gada_futex_wait_portable(uint32_t *addr, uint32_t expected,
                              int64_t timeout_ns)
{
    unsigned b = gada_futex_bucket(addr);
    pthread_mutex_lock(&gada_futex_table[b].lock);
    /* The waker changes the word first and takes this lock second, so
       it cannot slip between the comparison and the wait. */
    if (__atomic_load_n(addr, __ATOMIC_SEQ_CST) == expected) {
        if (timeout_ns < 0) {
            pthread_cond_wait(&gada_futex_table[b].changed,
                              &gada_futex_table[b].lock);
        } else {
            struct timespec until;
            clock_gettime(CLOCK_REALTIME, &until);
            gada_futex_add_ns(&until, timeout_ns);
            pthread_cond_timedwait(&gada_futex_table[b].changed,
                                   &gada_futex_table[b].lock, &until);
        }
    }
    pthread_mutex_unlock(&gada_futex_table[b].lock);
}

void gada_futex_wake_portable(uint32_t *addr)
{
    unsigned b = gada_futex_bucket(addr);
    pthread_mutex_lock(&gada_futex_table[b].lock);
    pthread_cond_broadcast(&gada_futex_table[b].changed);
    pthread_mutex_unlock(&gada_futex_table[b].lock);
}

/* ---- What the runtime calls ------------------------------------------ */

/*
 * Sleep while *addr == expected, for at most timeout_ns nanoseconds
 * (negative: no limit). May return early for no reason; the caller
 * reads the word again and decides.
 */
void gada_futex_wait(uint32_t *addr, uint32_t expected, int64_t timeout_ns)
{
#if defined(GADA_FUTEX_LINUX)
    if (timeout_ns < 0) {
        syscall(SYS_futex, addr, FUTEX_WAIT_PRIVATE, expected, NULL, NULL, 0);
    } else {
        struct timespec span;
        span.tv_sec = timeout_ns / 1000000000LL;
        span.tv_nsec = timeout_ns % 1000000000LL;
        syscall(SYS_futex, addr, FUTEX_WAIT_PRIVATE, expected, &span, NULL, 0);
    }
#elif defined(GADA_FUTEX_DARWIN)
    if (timeout_ns < 0) {
        os_sync_wait_on_address(addr, expected, sizeof *addr, 0);
    } else if (timeout_ns > 0) {
        os_sync_wait_on_address_with_timeout(
            addr, expected, sizeof *addr, 0, GADA_OS_CLOCK_MACH_ABSOLUTE_TIME,
            (uint64_t)timeout_ns);
    }
    /* A timeout of 0 is rejected by the kernel; it means "do not
       wait", which is what falling through does. */
#else
    gada_futex_wait_portable(addr, expected, timeout_ns);
#endif
}

/* Wake one thread sleeping on addr (every one, if all is non-zero). */
void gada_futex_wake(uint32_t *addr, int all)
{
#if defined(GADA_FUTEX_LINUX)
    syscall(SYS_futex, addr, FUTEX_WAKE_PRIVATE, all ? INT32_MAX : 1, NULL,
            NULL, 0);
#elif defined(GADA_FUTEX_DARWIN)
    if (all) {
        os_sync_wake_by_address_all(addr, sizeof *addr, 0);
    } else {
        os_sync_wake_by_address_any(addr, sizeof *addr, 0);
    }
#else
    (void)all;
    gada_futex_wake_portable(addr);
#endif
}
