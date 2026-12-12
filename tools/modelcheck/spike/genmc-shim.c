/*
 * Shim for pre-built IR that was compiled against the SYSTEM headers and therefore calls the
 * real pthread_create / pthread_join / __assert_fail, which GenMC does not know.
 * Gives those symbols bodies in terms of GenMC's intrinsics.
 *   genmc -rc11 --extra-input=genmc-shim.c program.bc
 * Do NOT include <pthread.h> or <assert.h> here: GenMC's own versions define the same names inline.
 */
#include <genmc_internal.h>

int pthread_create(long *thread, const void *attr, void *(*start)(void *), void *arg)
{
	*thread = __VERIFIER_thread_create((const __VERIFIER_attr_t *)attr, start, arg);
	return 0;
}

int pthread_join(long thread, void **retval)
{
	void *r = __VERIFIER_thread_join(thread);
	if (retval)
		*retval = r;
	return 0;
}

void __assert_fail(const char *expr, const char *file, unsigned int line, const char *func)
{
	(void)func;
	__VERIFIER_assert_fail(expr, file, (int)line);
}
