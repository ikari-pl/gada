/*
 * gada_async_clock.c - a cheap monotonic clock for the scheduler.
 *
 * A waker that finds the worker it wants busy asks how long that worker
 * has been away from the run queue (Gada.Async.Scheduler,
 * Run_Queue.Judge). The threshold is milliseconds and the question is
 * asked under the queue's lock, so the kernel's coarse clocks are the
 * right tool: they are read from memory the kernel shares with the
 * process, cost a few nanoseconds, tick every 1 to 4 ms, and never step
 * with the wall clock.
 *
 * Ada.Real_Time.Clock was used first. On macOS GNAT builds it on
 * gettimeofday, which is not monotonic.
 */

#include <time.h>

/* Nanoseconds since some fixed point; never 0 in practice, never
   decreasing. */
long long gada_coarse_monotonic_ns(void)
{
#if defined(__APPLE__)
    return (long long)clock_gettime_nsec_np(CLOCK_UPTIME_RAW_APPROX);
#else
    struct timespec t;
#if defined(CLOCK_MONOTONIC_COARSE)
    clock_gettime(CLOCK_MONOTONIC_COARSE, &t);
#else
    clock_gettime(CLOCK_MONOTONIC, &t);
#endif
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
#endif
}
