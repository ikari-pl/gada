/*
 * Bounded single-producer / multi-consumer work-stealing ring, modelled on
 * Go's per-P run queue (runtime/proc.go: runqput / runqget / runqgrab).
 *
 *   head, tail : 32-bit atomics, free-running (index = value % CAP)
 *   owner      : pushes at tail (slot write, then release-store of tail),
 *                pops at head by CAS
 *   thieves    : "steal half" - read head+tail, copy n slots, CAS head by n
 *
 * Harness: owner puts NITEMS items and pops some; NTHIEVES thieves each try
 * one steal; main joins everybody, drains the rest, and asserts that every
 * item was taken EXACTLY ONCE (no loss, no duplicate).
 *
 * Variants (compile with -D...):
 *   (none)             correct baseline
 *   BUG_TAIL_FIRST     owner publishes tail BEFORE writing the slot
 *   BUG_TAIL_RELAXED   owner publishes tail with a relaxed store (weak-memory-only bug)
 *   BUG_POP_NO_CAS     owner pop does load/store on head instead of CAS (check-then-act)
 *   BUG_GRAB_NO_RECHECK thief does not CAS head, just stores h+n
 *   PLAIN_SLOTS        slots are plain (non-atomic) pointers, as in Go's source;
 *                      a C11/RC11 data race (thief reads a slot the owner is rewriting,
 *                      and only discards it after its CAS fails)
 */
#include <assert.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdint.h>
#include <stddef.h>

#ifndef CAP
#define CAP 2
#endif
#ifndef NITEMS
#define NITEMS 3
#endif
#ifndef NTHIEVES
#define NTHIEVES 1
#endif
#ifndef OWNER_POPS
#define OWNER_POPS 1
#endif

typedef struct item { int id; } item;

#ifdef PLAIN_SLOTS
typedef item *slot_t;
#define SLOT_LOAD(s)     (*(s))
#define SLOT_STORE(s, v) (*(s) = (v))
#else
typedef _Atomic(item *) slot_t;
#define SLOT_LOAD(s)     atomic_load_explicit((s), memory_order_relaxed)
#define SLOT_STORE(s, v) atomic_store_explicit((s), (v), memory_order_relaxed)
#endif

typedef struct runq {
	_Atomic uint32_t head;
	_Atomic uint32_t tail;
	slot_t slots[CAP];
} runq;

static runq q;
static item items[NITEMS];

/* Owner only. Returns false if the ring is full. */
static bool runqput(runq *r, item *g)
{
	uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
	uint32_t t = atomic_load_explicit(&r->tail, memory_order_relaxed); /* owner-private */
	if (t - h >= CAP)
		return false;
#if defined(BUG_TAIL_FIRST)
	atomic_store_explicit(&r->tail, t + 1, memory_order_release);
	SLOT_STORE(&r->slots[t % CAP], g);
#elif defined(BUG_TAIL_RELAXED)
	SLOT_STORE(&r->slots[t % CAP], g);
	atomic_store_explicit(&r->tail, t + 1, memory_order_relaxed);
#else
	SLOT_STORE(&r->slots[t % CAP], g);
	atomic_store_explicit(&r->tail, t + 1, memory_order_release);
#endif
	return true;
}

/* Owner only. Returns NULL if empty. */
static item *runqget(runq *r)
{
	for (;;) {
		uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
		uint32_t t = atomic_load_explicit(&r->tail, memory_order_relaxed);
		if (t == h)
			return NULL;
		item *g = SLOT_LOAD(&r->slots[h % CAP]);
#ifdef BUG_POP_NO_CAS
		atomic_store_explicit(&r->head, h + 1, memory_order_release);
		return g;
#else
		if (atomic_compare_exchange_strong_explicit(&r->head, &h, h + 1,
							    memory_order_release,
							    memory_order_relaxed))
			return g;
#endif
	}
}

/* Any thread. Steals half (rounded up) into batch; returns the count. */
static uint32_t runqgrab(runq *r, item **batch)
{
	for (;;) {
		uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
		uint32_t t = atomic_load_explicit(&r->tail, memory_order_acquire);
		uint32_t n = t - h;
		n = n - n / 2;
		if (n == 0)
			return 0;
		if (n > CAP / 2 + (CAP & 1)) /* h and t were read inconsistently */
			continue;
		for (uint32_t i = 0; i < n; i++)
			batch[i] = SLOT_LOAD(&r->slots[(h + i) % CAP]);
#ifdef BUG_GRAB_NO_RECHECK
		atomic_store_explicit(&r->head, h + n, memory_order_release);
		return n;
#else
		if (atomic_compare_exchange_strong_explicit(&r->head, &h, h + n,
							    memory_order_release,
							    memory_order_relaxed))
			return n;
#endif
	}
}

/* ---- harness ---------------------------------------------------------- */

static item *owner_got[NITEMS];
static int owner_n;
static item *thief_got[NTHIEVES][CAP];
static uint32_t thief_n[NTHIEVES];

static void *owner(void *arg)
{
	(void)arg;
	int pops = 0;
	for (int i = 0; i < NITEMS; i++) {
		if (!runqput(&q, &items[i]))
			owner_got[owner_n++] = &items[i]; /* full: Go would use the global queue */
		if (pops < OWNER_POPS && i >= 1) {
			item *g = runqget(&q);
			pops++;
			if (g)
				owner_got[owner_n++] = g;
		}
	}
	return NULL;
}

static void *thief(void *arg)
{
	intptr_t me = (intptr_t)arg;
	thief_n[me] = runqgrab(&q, thief_got[me]);
	return NULL;
}

int main(void)
{
	pthread_t to, tt[NTHIEVES];
	int seen[NITEMS];

	for (int i = 0; i < NITEMS; i++) {
		items[i].id = i;
		seen[i] = 0;
	}
	pthread_create(&to, NULL, owner, NULL);
	for (intptr_t i = 0; i < NTHIEVES; i++)
		pthread_create(&tt[i], NULL, thief, (void *)i);
	pthread_join(to, NULL);
	for (int i = 0; i < NTHIEVES; i++)
		pthread_join(tt[i], NULL);

	/* drain what is left, single-threaded */
	for (item *g; (g = runqget(&q)) != NULL;)
		owner_got[owner_n++] = g;

	for (int i = 0; i < owner_n; i++) {
		assert(owner_got[i] != NULL);
		seen[owner_got[i]->id]++;
	}
	for (int k = 0; k < NTHIEVES; k++)
		for (uint32_t i = 0; i < thief_n[k]; i++) {
			assert(thief_got[k][i] != NULL);
			seen[thief_got[k][i]->id]++;
		}
	for (int i = 0; i < NITEMS; i++)
		assert(seen[i] == 1); /* exactly once: no loss, no duplicate */
	return 0;
}
