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
 * libgc scans a registered thread's stack from its current stack pointer
 * to the stack bottom it has recorded for that thread (pthread_stop_world.c
 * and darwin_stop_world.c, GC_push_all_stacks / GC_stack_range_for in
 * bdwgc 8.2). A goroutine runs on a libco stack, so:
 *
 *   - the RUNNING stack: on every switch the thread's recorded bottom is
 *     set to the cold end of the stack being switched to
 *     (GC_set_stackbottom, which gc.h documents as "the cool end of the
 *     user (coroutine) stack"). Otherwise the scan range runs from a
 *     libco stack pointer to the thread's original stack bottom - a span
 *     over unrelated memory that misses nothing only by accident.
 *
 *   - PARKED stacks (goroutines that yielded or parked, never-finished
 *     ones, and the thread's own stack while it runs a goroutine) are
 *     pushed by a push-other-roots hook (gc_mark.h,
 *     GC_set_push_other_roots), from the stack pointer saved at the
 *     switch to the stack's cold end. The hook chains to the previous
 *     one, which in a threaded libgc is what pushes the thread stacks.
 *
 * Atomicity: the stack bottom must never disagree with the stack the
 * thread is on while a collection looks at it. The collector holds the
 * allocator lock for the whole stop-the-world collection, so a switch
 * takes that lock (GC_alloc_lock), updates the bookkeeping and the
 * stack bottom, switches, and the code that resumes on the other side
 * releases it - either Switch's own continuation (a stack resumed where
 * it switched away) or gada_gc_stack_entered (a fresh stack's first
 * instruction). No collection can start inside that window, so no thread
 * is ever stopped half-way through a switch (Linux suspend signal or
 * Darwin thread_suspend alike). The lock is a plain mutex owned by the
 * OS thread, and both halves run on the same OS thread (libco contexts
 * never migrate, ADR-0007 section 4).
 *
 * The bookkeeping lists are likewise only changed under the allocator
 * lock, so the hook - which runs with that lock held and the world
 * stopped - always sees consistent lists.
 *
 * One more kind of memory is pushed by the same hook:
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
#include <stddef.h>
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
extern void GC_set_stackbottom(void *, const struct GC_stack_base *);
extern void GC_alloc_lock(void);
extern void GC_alloc_unlock(void);
extern void GC_push_all_eager(void *, void *);
extern void GC_set_push_other_roots(GC_push_other_roots_proc);
extern GC_push_other_roots_proc GC_get_push_other_roots(void);

/* One scanned stack: a coroutine stack, or a thread's own stack. */
typedef struct gada_stack {
    struct gada_stack *prev;
    struct gada_stack *next;
    char *hi;    /* cold end (stacks grow down on every v1 target) */
    void *sp;    /* stack pointer saved when it was switched away from;
                    NULL while it has never run */
    int running; /* 1 while some thread executes on it */
} gada_stack;

/* A coroutine stack is one malloc block: this header, then the stack
   proper. The stack's low address is the libco handle (co_derive places
   its register save area there), so header = handle - GADA_STACK_HDR. */
#define GADA_STACK_HDR 64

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
typedef struct {
    int registered;    /* thread is registered with the collector and its
                          own stack is in stacks_head */
    void *gc_handle;   /* GC_get_my_stackbottom's handle, for
                          GC_set_stackbottom */
    void *native_co;   /* libco handle of this thread's own stack (the
                          handle that was active at the first switch) */
    gada_stack native; /* this thread's own stack */
    gada_stack *current;
    int switch_locked; /* a switch into the running stack still holds the
                          allocator lock */
    int checked;       /* an unregistered thread asked libgc once */
} gada_thread_state;

static __thread gada_thread_state ts;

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

/* Push every stack nobody is running on and every scanned block. Runs
   with the allocator lock held and the world stopped. A running stack is
   scanned by libgc itself through its thread (sp .. the bottom Switch
   recorded). */
static void push_roots(void)
{
    gada_stack *s;
    gada_block *b;

    for (s = stacks_head; s != NULL; s = s->next)
        if (!s->running && s->sp != NULL)
            GC_push_all_eager(s->sp, s->hi);
    for (b = blocks_head; b != NULL; b = b->next)
        GC_push_all_eager(b->payload, b->payload + b->size);
    if (previous_push != NULL)
        previous_push();
}

static pthread_once_t init_once = PTHREAD_ONCE_INIT;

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
}

void gada_gc_initialize(void)
{
    pthread_once(&init_once, initialize_once);
}

/* Record the calling (registered) thread's own stack as a scannable
   stack. Its cold end is the bottom libgc recorded for the thread. */
static void attach_thread(void)
{
    struct GC_stack_base sb;

    ts.gc_handle = GC_get_my_stackbottom(&sb);
    ts.native.hi = (char *)sb.mem_base;
    ts.native.sp = NULL;
    ts.native.running = 1;
    ts.current = &ts.native;
    GC_alloc_lock();
    link_stack(&ts.native);
    GC_alloc_unlock();
    ts.registered = 1;
}

/* Register the calling thread (a scheduler worker) with the collector. */
void gada_gc_register_thread(void)
{
    struct GC_stack_base sb;

    gada_gc_initialize();
    GC_get_stack_base(&sb);
    GC_register_my_thread(&sb);
    attach_thread();
}

/* Undo gada_gc_register_thread. Must run on the thread's own stack. */
void gada_gc_unregister_thread(void)
{
    GC_alloc_lock();
    unlink_stack(&ts.native);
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

/* Allocate a coroutine stack of size bytes; returns its low address
   (the libco handle to pass to co_derive), or NULL. */
void *gada_gc_stack_allocate(size_t size)
{
    char *block = malloc(GADA_STACK_HDR + size);
    gada_stack *s = (gada_stack *)block;

    if (block == NULL)
        return NULL;
    s->hi = block + GADA_STACK_HDR + size;
    s->sp = NULL;
    s->running = 0;
    GC_alloc_lock();
    link_stack(s);
    GC_alloc_unlock();
    return block + GADA_STACK_HDR;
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

/* Free a stack from gada_gc_stack_allocate. It must not be running. */
void gada_gc_stack_free(void *low)
{
    gada_stack *s = (gada_stack *)((char *)low - GADA_STACK_HDR);

    GC_alloc_lock();
    unlink_stack(s);
    GC_alloc_unlock();
    free(s);
}

/* Release the allocator lock taken by the switch that brought control to
   the running stack. Called first thing on a fresh coroutine stack, and
   by gada_gc_switch when the switching stack is resumed. */
void gada_gc_stack_entered(void)
{
    if (ts.switch_locked) {
        ts.switch_locked = 0;
        GC_alloc_unlock();
    }
}

typedef void (*gada_switch_proc)(void *target);

/* The frame that switches. Every callee-saved register of the callers is
   already in gada_gc_switch's frame (above this one), and marker is in
   this frame, so [&marker, hi) covers every word the parked stack can
   hold a live pointer in. */
static __attribute__((noinline)) void
switch_inner(void *from_co, void *to_co, gada_switch_proc do_switch)
{
    volatile int marker = 0;
    gada_stack *from;
    gada_stack *to;
    struct GC_stack_base sb;

    /* The first switch on a thread starts on the thread's own stack:
       nothing can run on a coroutine stack before a switch reached it. */
    if (ts.native_co == NULL)
        ts.native_co = from_co;
    if (!ts.registered) {
        /* Workers attach in gada_gc_register_thread. The main thread is
           registered by GC_init itself and attaches here, on its first
           switch. Any other thread the collector does not know is not
           scanned at all, so it just switches; the answer is cached
           because asking libgc takes its lock. */
        if (!ts.checked) {
            ts.checked = 1;
            if (gada_gc_thread_is_registered())
                attach_thread();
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
    sb.mem_base = to->hi;

    GC_alloc_lock();
    from->sp = (void *)&marker;
    from->running = 0;
    to->running = 1;
    ts.current = to;
    GC_set_stackbottom(ts.gc_handle, &sb);
    ts.switch_locked = 1;
    do_switch(to_co);
    /* Resumed: whoever switched back to this stack left the lock held. */
    gada_gc_stack_entered();
    (void)marker;
}

void gada_gc_switch(void *from_co, void *to_co, gada_switch_proc do_switch)
{
    __builtin_unwind_init();
    switch_inner(from_co, to_co, do_switch);
    /* Keep the call above out of tail position: as a tail call it would
       pop this frame, and the registers spilled in it, before the stack
       is parked - leaving them only in libco's save area, which is not
       scanned. Context_Suite's register test covers this. */
    __asm__ volatile("" : : : "memory");
}
