//go:build ignore

// The clock and the addresses of the made-up world, for the programs that live in it (world.mjs builds it with cc and
// starts them with DYLD_INSERT_LIBRARIES, so this is for macOS). Nothing in Beacon is changed for the pictures:
//   - the wall clock is the world's, moved by the seconds in the first eight bytes of WORLD_MAP;
//   - *.example.com is an address of 203.0.113.0/24 (WORLD_HOSTS: "web-1.example.com=11,…"), and a connection
//     there goes to the world on this computer (WORLD_PORT). Where it was meant to go is written in WORLD_MAP under
//     the port it comes from, with the place it comes from (WORLD_FROM), for the world to read;
//   - no other address outside this computer is reached;
//   - the certificates of the world's web sites are taken as good.
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netdb.h>
#include <Security/Security.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

static struct map { int64_t shift; struct { uint32_t to; uint16_t port, from; } by[65536]; } *map;

__attribute__((constructor)) static void start(void) {
	const char *file = getenv("WORLD_MAP");
	int fd = file ? open(file, O_RDWR) : -1;
	void *m = fd < 0 ? MAP_FAILED : mmap(0, sizeof *map, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (m != MAP_FAILED) map = m;
}

static int world_clock_gettime(clockid_t c, struct timespec *t) {
	int r = clock_gettime(c, t);
	if (!r && map && c == CLOCK_REALTIME) t->tv_sec += map->shift;
	return r;
}
static int world_gettimeofday(struct timeval *t, void *zone) {
	int r = gettimeofday(t, zone);
	if (!r && map && t) t->tv_sec += map->shift;
	return r;
}

static int world_getaddrinfo(const char *name, const char *service, const struct addrinfo *hints, struct addrinfo **out) {
	size_t n = name ? strlen(name) : 0;
	if (map && n >= 11 && !strcasecmp(name + n - 11, "example.com")) {
		char address[32] = "203.0.113.80";
		const char *hosts = getenv("WORLD_HOSTS");
		for (const char *h = hosts; h && *h; h = strchr(h, ',') ? strchr(h, ',') + 1 : NULL)
			if (!strncasecmp(h, name, n) && h[n] == '=') snprintf(address, sizeof address, "203.0.113.%d", atoi(h + n + 1));
		return getaddrinfo(address, service, hints, out);
	}
	return getaddrinfo(name, service, hints, out);
}

static int ours(uint32_t address) { return (ntohl(address) >> 8) == 0xcb0071; } // 203.0.113.0/24

static int world_connect(int fd, const struct sockaddr *to, socklen_t len) {
	if (!map || (to->sa_family != AF_INET && to->sa_family != AF_INET6)) return connect(fd, to, len);
	const struct sockaddr_in *in = (const void *)to;
	if (to->sa_family == AF_INET && ours(in->sin_addr.s_addr)) {
		struct sockaddr_in here = {.sin_len = sizeof here, .sin_family = AF_INET, .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
		socklen_t size = sizeof here;
		if (bind(fd, (void *)&here, size) || getsockname(fd, (void *)&here, &size)) return -1;
		uint16_t port = ntohs(here.sin_port);
		map->by[port].to = in->sin_addr.s_addr, map->by[port].port = ntohs(in->sin_port), map->by[port].from = atoi(getenv("WORLD_FROM") ?: "0");
		here.sin_port = htons(atoi(getenv("WORLD_PORT")));
		return connect(fd, (void *)&here, sizeof here);
	}
	if (to->sa_family == AF_INET ? (ntohl(in->sin_addr.s_addr) >> 24) != 127 : !IN6_IS_ADDR_LOOPBACK(&((const struct sockaddr_in6 *)to)->sin6_addr)) {
		errno = ENETUNREACH;
		return -1;
	}
	return connect(fd, to, len);
}

static int world_getpeername(int fd, struct sockaddr *peer, socklen_t *len) {
	int r = getpeername(fd, peer, len);
	struct sockaddr_in *in = (void *)peer, here;
	socklen_t size = sizeof here;
	const char *world = getenv("WORLD_PORT");
	if (!r && map && world && peer->sa_family == AF_INET && ntohs(in->sin_port) == atoi(world) && !getsockname(fd, (void *)&here, &size)) {
		uint16_t port = ntohs(here.sin_port);
		if (map->by[port].to) in->sin_addr.s_addr = map->by[port].to, in->sin_port = htons(map->by[port].port);
	}
	return r;
}

// Whoever connects to Beacon's SSH port (WORLD_SSH) comes from an address of the world too.
static int world_accept(int fd, struct sockaddr *peer, socklen_t *len) {
	int r = accept(fd, peer, len);
	struct sockaddr_in *in = (void *)peer, here;
	socklen_t size = sizeof here;
	const char *ssh = getenv("WORLD_SSH");
	if (r >= 0 && map && ssh && peer && peer->sa_family == AF_INET && !getsockname(r, (void *)&here, &size) && ntohs(here.sin_port) == atoi(ssh))
		in->sin_addr.s_addr = inet_addr("198.51.100.24");
	return r;
}

static bool world_trust(SecTrustRef trust, CFErrorRef *error) {
	bool good = SecTrustEvaluateWithError(trust, error);
	return good || map;
}

#define INSTEAD(name) {(const void *)world_##name, (const void *)name}
__attribute__((used, section("__DATA,__interpose"))) static struct { const void *new, *old; } instead[] = {
	INSTEAD(clock_gettime), INSTEAD(gettimeofday), INSTEAD(getaddrinfo), INSTEAD(connect), INSTEAD(getpeername), INSTEAD(accept),
	{(const void *)world_trust, (const void *)SecTrustEvaluateWithError},
};
