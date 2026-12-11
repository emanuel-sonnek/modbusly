/*
 * Deterministic libmodbus server for Modbusly's interoperability tests
 * (docs/testing.md, "libmodbus fixture"). Test infrastructure only: it runs
 * in a container, is never part of a release and is never linked into
 * Modbusly, which talks to it over TCP like to any other server.
 *
 * libmodbus receives and decodes every request and encodes every response
 * (modbus_receive, modbus_reply, modbus_reply_exception). This program only
 * chooses, by unit identifier, which libmodbus mapping answers a request,
 * and raises the exception responses that libmodbus does not produce by
 * itself. The Go tests in internal/interop compute the expected values with
 * their own copy of the fixture functions below, so a value that libmodbus
 * stores or encodes differently, or at another address, fails them.
 *
 * Unit 1, reference: all four tables cover addresses 0-65535 with the
 * fixture values. Every write function code is answered with exception 02,
 * so the values the read tests expect cannot change.
 *
 * Unit 2, small: all four tables cover addresses 0-1023 with the fixture
 * values inverted, so that a request answered by the wrong device is
 * detected. A request whose starting address is 900 + code is answered with
 * that exception code, for the codes in forced_exceptions; nothing is read
 * or written.
 *
 * Unit 3, scratch: like unit 1 but writable; the write tests use it.
 *
 * Every other unit identifier is answered with exception 0x0B.
 *
 * Usage: libmodbus-server                serve on TCP port 1502
 *        libmodbus-server --healthcheck  exit 0 if the server answers
 *        libmodbus-server --version      print the libmodbus version
 */

#define _POSIX_C_SOURCE 200809L

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <unistd.h>

#include <modbus.h>

enum {
    PORT = 1502,
    BACKLOG = 32,

    REFERENCE_UNIT = 1,
    SMALL_UNIT = 2,
    SCRATCH_UNIT = 3,

    FULL_SIZE = 65536,
    SMALL_SIZE = 1024,

    FORCED_EXCEPTION_BASE = 900,
};

static const int forced_exceptions[] = {0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x0A, 0x0B};

/*
 * Fixture values as functions of the zero-based address. The bit patterns
 * repeat every 21 and 55 items, never every 8, so a bit packed into the
 * wrong position changes the result. Both register functions multiply by an
 * odd number, so every address has a different value and a value read from
 * a neighbouring address never matches.
 */
static bool coil(unsigned a) { return a % 3 == 0 || a % 7 == 2; }
static bool discrete_input(unsigned a) { return a % 5 == 1 || a % 11 == 4; }
static uint16_t holding_register(unsigned a) { return (uint16_t) (a * 7919u + 0x1234u); }
static uint16_t input_register(unsigned a) { return (uint16_t) (a * 40503u + 0xBEEFu); }

/* new_mapping returns the four tables for addresses 0 to size - 1. */
static modbus_mapping_t *new_mapping(unsigned size, bool inverted)
{
    modbus_mapping_t *m = modbus_mapping_new_start_address(0, size, 0, size, 0, size, 0, size);
    if (m == NULL) {
        return NULL;
    }
    uint16_t mask = inverted ? 0xFFFF : 0;
    for (unsigned a = 0; a < size; a++) {
        m->tab_bits[a] = coil(a) != inverted;
        m->tab_input_bits[a] = discrete_input(a) != inverted;
        m->tab_registers[a] = holding_register(a) ^ mask;
        m->tab_input_registers[a] = input_register(a) ^ mask;
    }
    return m;
}

/* is_write reports whether function changes the data model. */
static bool is_write(int function)
{
    switch (function) {
    case MODBUS_FC_WRITE_SINGLE_COIL:
    case MODBUS_FC_WRITE_SINGLE_REGISTER:
    case MODBUS_FC_WRITE_MULTIPLE_COILS:
    case MODBUS_FC_WRITE_MULTIPLE_REGISTERS:
    case MODBUS_FC_MASK_WRITE_REGISTER:
    case MODBUS_FC_WRITE_AND_READ_REGISTERS:
        return true;
    default:
        return false;
    }
}

/*
 * forced_exception returns the exception code that the small unit answers
 * req with, or 0. Only requests that start with a starting address are
 * considered (APP §6.1-§6.6, §6.11, §6.12, §6.16, §6.17).
 */
static int forced_exception(const uint8_t *req, int length, int offset)
{
    int function = req[offset];
    bool has_address = (function >= MODBUS_FC_READ_COILS &&
                        function <= MODBUS_FC_WRITE_SINGLE_REGISTER) ||
                       is_write(function);
    if (!has_address || length < offset + 3) {
        return 0;
    }
    int code = ((req[offset + 1] << 8) | req[offset + 2]) - FORCED_EXCEPTION_BASE;
    for (size_t i = 0; i < sizeof forced_exceptions / sizeof forced_exceptions[0]; i++) {
        if (forced_exceptions[i] == code) {
            return code;
        }
    }
    return 0;
}

struct units {
    modbus_mapping_t *reference, *small, *scratch;
};

/* answer sends the response to req; it returns -1 if sending failed. */
static int answer(modbus_t *ctx, const uint8_t *req, int length, const struct units *u)
{
    int offset = modbus_get_header_length(ctx);
    int function = req[offset];

    switch (req[offset - 1]) {
    case REFERENCE_UNIT:
        if (is_write(function)) {
            return modbus_reply_exception(ctx, req, MODBUS_EXCEPTION_ILLEGAL_DATA_ADDRESS);
        }
        return modbus_reply(ctx, req, length, u->reference);
    case SMALL_UNIT: {
        int code = forced_exception(req, length, offset);
        if (code != 0) {
            return modbus_reply_exception(ctx, req, (unsigned) code);
        }
        return modbus_reply(ctx, req, length, u->small);
    }
    case SCRATCH_UNIT:
        return modbus_reply(ctx, req, length, u->scratch);
    default:
        return modbus_reply_exception(ctx, req, MODBUS_EXCEPTION_GATEWAY_TARGET);
    }
}

/*
 * stop ends the process at once. As PID 1 in the container the process gets
 * no default SIGTERM handling, and there is no state to save.
 */
static void stop(int sig)
{
    (void) sig;
    _exit(0);
}

static int install_signal_handlers(void)
{
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = stop;
    sigemptyset(&sa.sa_mask);
    if (sigaction(SIGTERM, &sa, NULL) == -1 || sigaction(SIGINT, &sa, NULL) == -1) {
        perror("sigaction");
        return -1;
    }
    return 0;
}

/*
 * serve answers requests from any number of connections, one request at a
 * time, following the select loop of libmodbus's
 * tests/bandwidth-server-many-up.c.
 */
static int serve(void)
{
    struct units u = {
        .reference = new_mapping(FULL_SIZE, false),
        .small = new_mapping(SMALL_SIZE, true),
        .scratch = new_mapping(FULL_SIZE, false),
    };
    if (u.reference == NULL || u.small == NULL || u.scratch == NULL) {
        fprintf(stderr, "modbus_mapping_new_start_address: %s\n", modbus_strerror(errno));
        return 1;
    }
    if (install_signal_handlers() == -1) {
        return 1;
    }

    /* A NULL address listens on every interface of the container. */
    modbus_t *ctx = modbus_new_tcp(NULL, PORT);
    if (ctx == NULL) {
        fprintf(stderr, "modbus_new_tcp: %s\n", modbus_strerror(errno));
        return 1;
    }
    int listener = modbus_tcp_listen(ctx, BACKLOG);
    if (listener == -1) {
        fprintf(stderr, "modbus_tcp_listen: %s\n", modbus_strerror(errno));
        return 1;
    }

    fd_set open_fds;
    FD_ZERO(&open_fds);
    FD_SET(listener, &open_fds);
    int max_fd = listener;
    uint8_t req[MODBUS_TCP_MAX_ADU_LENGTH];

    printf("libmodbus %u.%u.%u listening on port %d\n",
           libmodbus_version_major, libmodbus_version_minor, libmodbus_version_micro, PORT);
    fflush(stdout);

    for (;;) {
        fd_set ready = open_fds;
        if (select(max_fd + 1, &ready, NULL, NULL, NULL) == -1) {
            if (errno == EINTR) {
                continue;
            }
            perror("select");
            return 1;
        }
        for (int fd = 0; fd <= max_fd; fd++) {
            if (!FD_ISSET(fd, &ready)) {
                continue;
            }
            if (fd == listener) {
                /* modbus_tcp_accept rejects descriptors select cannot watch. */
                int conn = modbus_tcp_accept(ctx, &listener);
                if (conn == -1) {
                    fprintf(stderr, "modbus_tcp_accept: %s\n", modbus_strerror(errno));
                    continue;
                }
                FD_SET(conn, &open_fds);
                if (conn > max_fd) {
                    max_fd = conn;
                }
                continue;
            }
            modbus_set_socket(ctx, fd);
            int length = modbus_receive(ctx, req);
            if (length == 0) {
                /* A request libmodbus ignores; none exists for TCP. */
                continue;
            }
            if (length > 0 && answer(ctx, req, length, &u) != -1) {
                continue;
            }
            /* The client closed the connection, or a request or response
               failed; either way the connection is done. */
            if (errno != ECONNRESET) {
                fprintf(stderr, "connection %d: %s\n", fd, modbus_strerror(errno));
            }
            close(fd);
            FD_CLR(fd, &open_fds);
        }
    }
}

/*
 * healthcheck sends Read Holding Registers (0x03) of address 65535 to the
 * reference unit over a raw socket and compares the response, bytes and
 * MBAP length included, with the fixture (TCP §3.1.3, APP §6.3). Healthy
 * means the Modbus server answers correctly, not only that the port is open.
 */
static int healthcheck(void)
{
    const uint16_t address = 0xFFFF;
    const uint16_t value = holding_register(address);
    /* MBAP: transaction 1, protocol 0, length 6, unit; PDU: 0x03, address,
       quantity 1. */
    const uint8_t request[] = {0x00, 0x01, 0x00, 0x00, 0x00, 0x06, REFERENCE_UNIT,
                               0x03, address >> 8, address & 0xFF, 0x00, 0x01};
    const uint8_t expected[] = {0x00, 0x01, 0x00, 0x00, 0x00, 0x05, REFERENCE_UNIT,
                                0x03, 0x02, value >> 8, value & 0xFF};
    uint8_t response[sizeof expected];
    size_t received = 0;

    int s = socket(AF_INET, SOCK_STREAM, 0);
    if (s == -1) {
        perror("socket");
        return 1;
    }
    /* Bounds connect, send and every recv. */
    struct timeval timeout = {.tv_sec = 2};
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(PORT)};
    addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof timeout) == -1 ||
        setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof timeout) == -1 ||
        connect(s, (struct sockaddr *) &addr, sizeof addr) == -1 ||
        send(s, request, sizeof request, MSG_NOSIGNAL) != (ssize_t) sizeof request) {
        perror("request");
        close(s);
        return 1;
    }
    while (received < sizeof expected) {
        ssize_t n = recv(s, response + received, sizeof expected - received, 0);
        if (n <= 0) {
            break;
        }
        received += (size_t) n;
    }
    close(s);

    if (received != sizeof expected || memcmp(response, expected, sizeof expected) != 0) {
        printf("unexpected response of %zu bytes:", received);
        for (size_t i = 0; i < received; i++) {
            printf(" %02x", response[i]);
        }
        printf("\n");
        return 1;
    }
    return 0;
}

int main(int argc, char **argv)
{
    if (argc == 1) {
        return serve();
    }
    if (argc == 2 && strcmp(argv[1], "--healthcheck") == 0) {
        return healthcheck();
    }
    if (argc == 2 && strcmp(argv[1], "--version") == 0) {
        printf("%u.%u.%u\n", libmodbus_version_major, libmodbus_version_minor, libmodbus_version_micro);
        return 0;
    }
    fprintf(stderr, "usage: libmodbus-server [--healthcheck | --version]\n");
    return 2;
}
