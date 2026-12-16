/*
 * Lets stress-ng leave a core dump when a stressor crashes. CI preloads it
 * into stress-ng alone (the posix job in .github/workflows/client.yml):
 *
 *   cc -shared -fPIC -o coredump.so stress-ng-coredump.c
 *   ulimit -c unlimited
 *   LD_PRELOAD=$PWD/coredump.so stress-ng ...
 *
 * On its own stress-ng never leaves a usable core: it catches the fatal
 * signals and exits, sets its core limit to 0, and has coredump_filter leave
 * all memory out. This ignores those three requests and passes every other
 * call on.
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <signal.h>
#include <stdarg.h>
#include <stddef.h>
#include <string.h>
#include <sys/resource.h>
#include <sys/syscall.h>
#include <unistd.h>

int sigaction(int sig, const struct sigaction *act, struct sigaction *old)
{
	static int (*next)(int, const struct sigaction *, struct sigaction *);

	if (!next)
		next = dlsym(RTLD_NEXT, "sigaction");
	if (sig == SIGSEGV || sig == SIGBUS || sig == SIGILL || sig == SIGFPE)
		act = NULL; /* Only report the current action. */
	return next(sig, act, old);
}

int setrlimit(__rlimit_resource_t resource, const struct rlimit *lim)
{
	if (resource == RLIMIT_CORE)
		return 0;
	return (int)syscall(SYS_prlimit64, 0, resource, lim, NULL);
}

/* The same call on 64-bit Linux, under the name large file builds use. */
int setrlimit64(__rlimit_resource_t resource, const struct rlimit64 *lim)
{
	return setrlimit(resource, (const struct rlimit *)lim);
}

/* stress-ng is a large file build, so its open() is open64(). */
int open64(const char *path, int flags, ...)
{
	mode_t mode = 0;

	if (flags & (O_CREAT | __O_TMPFILE)) {
		va_list ap;

		va_start(ap, flags);
		mode = va_arg(ap, mode_t);
		va_end(ap);
	}
	if (!strcmp(path, "/proc/self/coredump_filter"))
		path = "/dev/null";
	return openat(AT_FDCWD, path, flags | O_LARGEFILE, mode);
}
