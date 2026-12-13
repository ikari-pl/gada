/*
 * gada_core_memory_roots.c - collector roots for scheduler threads and
 * coroutine (goroutine) stacks.
 *
 * Bound from Ada by the private child Gada.Core.Memory.Libgc and used
 * only through Gada.Core.Memory and Gada.Core.Memory.Stacks. Written in
 * C because the context-switch protocol needs two things Ada cannot
 * express portably: forcing every callee-saved register onto the stack
 * (__builtin_unwind_init) and taking an exact stack-pointer bound in the
 * frame that performs the switch.
 *
 * libgc scans a registered thread's stack from the stack pointer it stopped
 * at to the stack bottom it recorded at registration. A goroutine runs on
 * a libco stack, so that range would be wrong. Two hooks put it right
 * (both run with the allocator lock held and the world stopped):
 *
 *   - correct_sp, libgc's stack pointer corrector (GC_set_sp_corrector),
 *     is called for every thread libgc is about to scan, with the stopped
 *     stack pointer. If that lies in a coroutine stack, the thread is LIVE
 *     there: the hook notes it and gives libgc the thread's own stack to
 *     scan instead, from where the thread left it.
 *
 *   - push_roots, a push-other-roots hook (GC_set_push_other_roots), first
 *     calls the previous hook, which makes libgc scan the threads, then
 *     pushes each live coroutine stack from the stopped stack pointer and
 *     every other stack from the pointer its last switch saved.
 *
 * A switch takes no lock and a collection may stop a thread anywhere in
 * it, because which stack is live is decided from the stopped stack
 * pointer, never from the bookkeeping. The bookkeeping only has to be
 * true on both sides of the stack pointer change: before it, the stack
 * being left already has its saved pointer (below which nothing is live)
 * and the thread names both stacks (leaving, current); after it, the
 * stack being left is covered by that pointer and the registers it needs
 * were spilled to it first. The order of those writes matters (leaving
 * must be set before current, or neither names the stack being left), but
 * only to a collection that stops this same thread, so signal fences are
 * enough.
 *
 * GNAT runs its SIGSEGV handler on an alternate signal stack. A thread
 * stopped there has its stack pointer in neither stack: if it was on a
 * coroutine, the alternate stack from the pointer up and the whole
 * coroutine stack are pushed. (A fault on the thread's own stack is not
 * covered; see docs/imperfections.md.)
 *
 * A registered thread must call gada_gc_unregister_thread before it ends:
 * its state is thread-local and the lists would keep pointing into it.
 *
 * The lists (stacks, threads, blocks) change only under the allocator
 * lock, so the hooks always see them consistent. A thread's leaving
 * pointer is cleared when that stack is freed.
 *
 * Two more kinds of memory are pushed by the same hook:
 *
 *   - SECONDARY STACKS, where GNAT puts results of caller-unknown size
 *     (unconstrained arrays, class-wide values). Every stack in the list,
 *     a thread's own or a coroutine's, has one; see push_secondary.
 *
 *   - SCANNED BLOCKS (Gada.Core.Memory.Allocate_Uncollectable): records
 *     outside the collected heap that hold collected pointers. They are
 *     malloc blocks on a list, not GC_malloc_uncollectable ones, because
 *     a libgc allocation may start a collection, and libgc aborts
 *     ("Collecting from unknown thread") when the allocating thread is
 *     not registered. Scheduler.Spawn allocates one on whatever task
 *     calls it.
 *
 * Only the libgc entry points used here are declared, in the narrow
 * binding style of gada-core-memory-libgc.ads, instead of including gc.h
 * (which is not on the default include path of the Alire GNAT on macOS).
 * The declarations match bdwgc 8.2's gc.h / gc_mark.h on the hosted v1
 * targets (amd64 and aarch64, where struct GC_stack_base has only
 * mem_base and GC_CALL is empty).
 */

#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

struct GC_stack_base {
    void *mem_base; /* the cold end (bottom) of the stack */
};

typedef void (*GC_push_other_roots_proc)(void);

extern void GC_init(void);
extern int GC_is_init_called(void);
extern void GC_allow_register_threads(void);
extern int GC_get_stack_base(struct GC_stack_base *);
extern int GC_register_my_thread(const struct GC_stack_base *);
extern int GC_unregister_my_thread(void);
extern int GC_thread_is_registered(void);
extern void *GC_get_my_stackbottom(struct GC_stack_base *);
typedef void (*GC_sp_corrector_proc)(void **, void *);
extern void GC_set_sp_corrector(GC_sp_corrector_proc);
extern GC_sp_corrector_proc GC_get_sp_corrector(void);
extern void GC_alloc_lock(void);
extern void GC_alloc_unlock(void);
extern void GC_push_all_eager(void *, void *);
extern void GC_set_push_other_roots(GC_push_other_roots_proc);
extern GC_push_other_roots_proc GC_get_push_other_roots(void);

/* GNAT's System.Secondary_Stack.SS_Chunk and SS_Stack on 64-bit targets.
   They are private there, so the layout is repeated here (checked with
   -gnatR2 on GNAT 14.2 x86-64 Linux and GNAT 15.1 aarch64 macOS) and
   check_secondary stops the program if a toolchain lays them out
   differently. */
typedef struct ss_chunk {
    int64_t size;
    struct ss_chunk *next;
    int64_t size_up_to_chunk;
    _Alignas(16) char memory[];
} ss_chunk;

typedef struct {
    int64_t default_chunk_size;
    unsigned char freeable;
    int64_t high_water_mark;
    int64_t top_byte; /* 1-based first free byte of top_chunk->memory */
    ss_chunk *top_chunk;
    _Alignas(16) char static_chunk[];
} ss_stack;

/* One scanned stack: a coroutine stack, or a thread's own stack. */
typedef struct gada_stack {
    struct gada_stack *prev;
    struct gada_stack *next;
    char *hi;    /* cold end (stacks grow down on every v1 target) */
    void *sp;    /* stack pointer saved when it was switched away from;
                    NULL while it has never run */
    ss_stack *secondary; /* its secondary stack */
    void *entry;   /* a coroutine's entry, until it takes it */
    void *exit_to; /* the libco handle to switch to when the entry returns */
    int running;   /* set during a collection: a stopped thread is on it */
} gada_stack;

/* A coroutine stack is one malloc block: this header, then the stack
   proper. The stack's low address is the libco handle (co_derive places
   its register save area there), so header = handle - GADA_STACK_HDR. */
#define GADA_STACK_HDR 64
_Static_assert(sizeof(gada_stack) <= GADA_STACK_HDR, "stack header");

/* Every stack that may be parked. Changed only under the allocator lock. */
static gada_stack *stacks_head = NULL;

/* Every scanned block. Changed only under the allocator lock. */
typedef struct gada_block {
    struct gada_block *prev;
    struct gada_block *next;
    size_t size;
    _Alignas(16) char payload[];
} gada_block;

static gada_block *blocks_head = NULL;

static GC_push_other_roots_proc previous_push = NULL;

/* Per-OS-thread switching state. */
typedef struct gada_thread_state {
    struct gada_thread_state *prev_thread;
    struct gada_thread_state *next_thread;
    pthread_t id;
    void *live_sp;     /* during a collection: where the thread stopped */
    gada_stack *live;  /* and the coroutine stack that lies in, or NULL */
    _Atomic(gada_stack *) leaving; /* the stack the latest switch came
                          from; cleared when that stack is freed */
    char *alt_lo;      /* the thread's alternate signal stack, or NULL */
    char *alt_hi;
    int registered;    /* thread is registered with the collector and its
                          own stack is in stacks_head */
    void *native_co;   /* libco handle of this thread's own stack (the
                          handle that was active at the first switch) */
    gada_stack native; /* this thread's own stack */
    gada_stack *current;
    int checked;       /* an unregistered thread asked libgc once */
} gada_thread_state;

static __thread gada_thread_state ts;

/* Every registered thread. Changed only under the allocator lock. */
static gada_thread_state *threads_head = NULL;

static void link_stack(gada_stack *s)
{
    s->prev = NULL;
    s->next = stacks_head;
    if (stacks_head != NULL)
        stacks_head->prev = s;
    stacks_head = s;
}

static void unlink_stack(gada_stack *s)
{
    if (s->prev != NULL)
        s->prev->next = s->next;
    else
        stacks_head = s->next;
    if (s->next != NULL)
        s->next->prev = s->prev;
    s->prev = s->next = NULL;
}

/* Push the used part of a secondary stack: every chunk below the top one,
   and the top one up to its first free byte. A running thread may have
   been stopped half-way through writing its two-word Top (an allocation
   or a release), so there the top chunk is pushed whole: whichever of the
   two chunks Top names, everything live lies in it or below it. Chunks
   above the top are free and may be mid-deallocation: not touched. */
static void push_secondary(ss_stack *ss, int running)
{
    ss_chunk *top = ss->top_chunk;
    ss_chunk *c;

    for (c = (ss_chunk *)ss->static_chunk; c != NULL && c != top; c = c->next)
        GC_push_all_eager(c->memory, c->memory + c->size);
    if (c != NULL)
        GC_push_all_eager(c->memory,
                          c->memory + (running ? c->size : ss->top_byte - 1));
}

/* Whether sp lies in s, a coroutine stack of thread t. */
static int on_coroutine(const gada_stack *s, const gada_thread_state *t,
                        const char *sp)
{
    return s != NULL && s != &t->native
           && sp >= (const char *)s + GADA_STACK_HDR && sp <= s->hi;
}

/* libgc's stack pointer corrector: called for every thread it scans, with
   the lock held and the world stopped. */
static void correct_sp(void **sp, void *id)
{
    gada_thread_state *t;

    for (t = threads_head; t != NULL; t = t->next_thread)
        if (pthread_equal(t->id, (pthread_t)id))
            break;
    if (t == NULL)
        return;
    if (t->alt_lo != NULL && t->current != &t->native
        && (char *)*sp >= t->alt_lo && (char *)*sp <= t->alt_hi) {
        GC_push_all_eager(*sp, t->alt_hi);
        t->live = t->current;
        t->live->running = 1;
        t->live_sp = (char *)t->live + GADA_STACK_HDR;
        *sp = t->native.sp;
        return;
    }
    /* One expression, so that no line runs only when a collection
       stops the thread half way through a switch (still on `leaving`). */
    t->live = on_coroutine(t->current, t, *sp) ? t->current
              : on_coroutine(t->leaving, t, *sp) ? t->leaving : NULL;
    if (t->live == NULL) {
        t->native.running = 1;
        return;
    }
    t->live->running = 1;
    t->live_sp = *sp;
    *sp = t->native.sp;
}

/* Push every stack, every secondary stack and every scanned block. Runs
   with the allocator lock held and the world stopped. */
static void push_roots(void)
{
    gada_stack *s;
    gada_block *b;
    gada_thread_state *t;

    for (t = threads_head; t != NULL; t = t->next_thread)
        t->live = NULL;
    for (s = stacks_head; s != NULL; s = s->next)
        s->running = 0;
    if (previous_push != NULL)
        previous_push();
    for (t = threads_head; t != NULL; t = t->next_thread)
        if (t->live != NULL)
            GC_push_all_eager(t->live_sp, t->live->hi);
    for (s = stacks_head; s != NULL; s = s->next) {
        if (!s->running && s->sp != NULL)
            GC_push_all_eager(s->sp, s->hi);
        /* A stack neither live nor parked has never run, or belongs to a
           thread that is not registered and so was not stopped. */
        if (s->running || s->sp != NULL)
            push_secondary(s->secondary, s->running);
    }
    for (b = blocks_head; b != NULL; b = b->next)
        GC_push_all_eager(b->payload, b->payload + b->size);
}

/* Record the calling (registered) thread's own stack as a scannable
   stack. Its cold end is the bottom libgc recorded for the thread. */
static void attach_thread(void *secondary)
{
    struct GC_stack_base sb;
    stack_t alt;

    ts.alt_lo = NULL;
    if (sigaltstack(NULL, &alt) == 0 && !(alt.ss_flags & SS_DISABLE)) {
        ts.alt_lo = alt.ss_sp;
        ts.alt_hi = ts.alt_lo + alt.ss_size;
    }
    GC_get_my_stackbottom(&sb);
    ts.native.hi = (char *)sb.mem_base;
    ts.native.sp = NULL;
    ts.native.secondary = secondary;
    ts.current = &ts.native;
    ts.leaving = NULL;
    ts.id = pthread_self();
    GC_alloc_lock();
    link_stack(&ts.native);
    ts.prev_thread = NULL;
    ts.next_thread = threads_head;
    if (threads_head != NULL)
        threads_head->prev_thread = &ts;
    threads_head = &ts;
    GC_alloc_unlock();
    ts.registered = 1;
}

/* gada_gc_initialize's argument, for initialize_once. */
static __thread void *init_secondary;

static void initialize_once(void)
{
    GC_init();
    /* Required before any GC_register_my_thread (gc.h); also turns the
       allocator lock on, which the root list relies on. */
    GC_allow_register_threads();
    GC_alloc_lock();
    previous_push = GC_get_push_other_roots();
    GC_set_push_other_roots(push_roots);
    GC_alloc_unlock();
    GC_set_sp_corrector(correct_sp);
    if (GC_get_sp_corrector() != correct_sp) {
        fputs("fatal error: gada: this libgc has no stack pointer"
              " corrector\n", stderr);
        abort();
    }
    /* Attach the main thread, which GC_init registered: its secondary
       stack must be a root even if it never switches. */
    if (GC_thread_is_registered())
        attach_thread(init_secondary);
}

/* secondary is the calling thread's current secondary stack. */
void gada_gc_initialize(void *secondary)
{
    static pthread_once_t once = PTHREAD_ONCE_INIT;

    init_secondary = secondary;
    pthread_once(&once, initialize_once);
}

/* Register the calling thread (a scheduler worker) with the collector.
   A no-op on a thread already attached (the main thread, a repeated
   call): linking its stack twice would make the stack list cyclic. */
void gada_gc_register_thread(void *secondary)
{
    struct GC_stack_base sb;

    gada_gc_initialize(secondary);
    if (ts.registered)
        return;
    GC_get_stack_base(&sb);
    GC_register_my_thread(&sb);
    attach_thread(secondary);
}

/* Undo gada_gc_register_thread. Must run on the thread's own stack. A
   no-op on a thread not attached: unlinking a stack that is not in the
   list would drop every other one. */
void gada_gc_unregister_thread(void)
{
    if (!ts.registered)
        return;
    GC_alloc_lock();
    unlink_stack(&ts.native);
    if (ts.prev_thread != NULL)
        ts.prev_thread->next_thread = ts.next_thread;
    else
        threads_head = ts.next_thread;
    if (ts.next_thread != NULL)
        ts.next_thread->prev_thread = ts.prev_thread;
    GC_alloc_unlock();
    ts.registered = 0;
    ts.native_co = NULL;
    ts.current = NULL;
    GC_unregister_my_thread();
}

int gada_gc_thread_is_registered(void)
{
    return GC_is_init_called() && GC_thread_is_registered();
}

/* Stop the program if a secondary stack fresh from SS_Init is not laid
   out as ss_stack says: scanning it would miss live pointers. */
static void check_secondary(const ss_stack *ss, size_t size)
{
    const ss_chunk *c = (const ss_chunk *)ss->static_chunk;

    if (ss->default_chunk_size == (int64_t)size && ss->top_byte == 1
        && ss->top_chunk == c && c->size == (int64_t)size
        && c->next == NULL && c->size_up_to_chunk == 0)
        return;
    fputs("fatal error: gada: this GNAT's secondary stack layout is not the"
          " one gada_core_memory_roots.c knows\n", stderr);
    abort();
}

/* Allocate a coroutine stack of size bytes; returns its low address
   (the libco handle to pass to co_derive), or NULL. secondary is its
   fresh secondary stack, of secondary_size bytes. */
void *gada_gc_stack_allocate(size_t size, void *secondary,
                             size_t secondary_size)
{
    char *block = malloc(GADA_STACK_HDR + size);
    gada_stack *s = (gada_stack *)block;

    if (block == NULL)
        return NULL;
    check_secondary(secondary, secondary_size);
    s->secondary = secondary;
    s->hi = block + GADA_STACK_HDR + size;
    s->sp = NULL;
    s->running = 0;
    s->entry = NULL;
    s->exit_to = NULL;
    GC_alloc_lock();
    link_stack(s);
    GC_alloc_unlock();
    return block + GADA_STACK_HDR;
}

/* The secondary stack given to gada_gc_stack_allocate for low. */
void *gada_gc_stack_secondary(void *low)
{
    return ((gada_stack *)((char *)low - GADA_STACK_HDR))->secondary;
}

void gada_gc_stack_set_entry(void *low, void *entry)
{
    ((gada_stack *)((char *)low - GADA_STACK_HDR))->entry = entry;
}

void *gada_gc_stack_entry(void *low)
{
    return ((gada_stack *)((char *)low - GADA_STACK_HDR))->entry;
}

void *gada_gc_stack_exit(void *low)
{
    return ((gada_stack *)((char *)low - GADA_STACK_HDR))->exit_to;
}

/* Allocate size zeroed bytes that are scanned until released; NULL when
   out of memory. Safe on any thread, registered or not (the collector
   must be initialised, so that the lock is on). */
void *gada_gc_block_allocate(size_t size)
{
    gada_block *b = calloc(1, sizeof(gada_block) + size);

    if (b == NULL)
        return NULL;
    b->size = size;
    GC_alloc_lock();
    b->next = blocks_head;
    if (blocks_head != NULL)
        blocks_head->prev = b;
    blocks_head = b;
    GC_alloc_unlock();
    return b->payload;
}

void gada_gc_block_free(void *payload)
{
    gada_block *b;

    if (payload == NULL)
        return;
    b = (gada_block *)((char *)payload - offsetof(gada_block, payload));
    GC_alloc_lock();
    if (b->prev != NULL)
        b->prev->next = b->next;
    else
        blocks_head = b->next;
    if (b->next != NULL)
        b->next->prev = b->prev;
    GC_alloc_unlock();
    free(b);
}

/* Free a stack from gada_gc_stack_allocate. It must not be running. Its
   secondary stack belongs to the caller. */
void gada_gc_stack_free(void *low)
{
    gada_stack *s = (gada_stack *)((char *)low - GADA_STACK_HDR);
    gada_thread_state *t;

    GC_alloc_lock();
    unlink_stack(s);
    /* The worker that ran a finished goroutine has just switched away from
       it, and correct_sp must not read a freed stack. */
    for (t = threads_head; t != NULL; t = t->next_thread) {
        gada_stack *expected = s;

        /* Compare and swap: the thread may be storing another stack. */
        atomic_compare_exchange_strong(&t->leaving, &expected, NULL);
    }
    GC_alloc_unlock();
    free(s);
}

typedef void (*gada_switch_proc)(void *target);

/* The frame that switches. Every callee-saved register of the callers is
   already in gada_gc_switch's frame (above this one), and marker is in
   this frame, so [&marker, hi) covers every word the parked stack can
   hold a live pointer in. */
static __attribute__((noinline)) void
switch_inner(void *from_co, void *to_co, gada_switch_proc do_switch,
             void *secondary)
{
    volatile int marker = 0;
    gada_stack *from;
    gada_stack *to;

    /* The first switch on a thread starts on the thread's own stack:
       nothing can run on a coroutine stack before a switch reached it. */
    if (ts.native_co == NULL)
        ts.native_co = from_co;
    if (to_co != ts.native_co) {
        gada_stack *t = (gada_stack *)((char *)to_co - GADA_STACK_HDR);
        /* Where the coroutine goes when its entry returns: the thread
           stack that last switched into it, since it may since have
           moved to another thread (ADR-0014, item 1); failing that, the
           coroutine that first did. */
        if (from_co == ts.native_co || t->exit_to == NULL)
            t->exit_to = from_co;
    }
    if (!ts.registered) {
        /* Workers attach in gada_gc_register_thread and the main thread
           in gada_gc_initialize. A thread libgc learned about some other
           way attaches here, on its first switch. One the collector does
           not know is not scanned at all, so it just switches; the answer
           is cached because asking libgc takes its lock. */
        if (!ts.checked) {
            ts.checked = 1;
            if (gada_gc_thread_is_registered())
                attach_thread(secondary);
        }
        if (!ts.registered) {
            do_switch(to_co);
            return;
        }
    }
    to = (to_co == ts.native_co)
           ? &ts.native
           : (gada_stack *)((char *)to_co - GADA_STACK_HDR);
    from = ts.current;
    from->sp = (void *)&marker;
    atomic_store_explicit(&ts.leaving, from, memory_order_relaxed);
    atomic_signal_fence(memory_order_seq_cst);
    ts.current = to;
    atomic_signal_fence(memory_order_seq_cst);
    do_switch(to_co);
    (void)marker;
}

/* secondary is the calling thread's current secondary stack. */
void gada_gc_switch(void *from_co, void *to_co, gada_switch_proc do_switch,
                    void *secondary)
{
    __builtin_unwind_init();
    switch_inner(from_co, to_co, do_switch, secondary);
    /* Keep the call above out of tail position: as a tail call it would
       pop this frame, and the registers spilled in it, before the stack
       is parked - leaving them only in libco's save area, which is not
       scanned. Context_Suite's register test covers this. */
    __asm__ volatile("" : : : "memory");
}
