#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <termios.h>
#include <unistd.h>
#include <sys/types.h>
#include <tomcrypt.h>

#define ITERATIONS 210000
#define MIN_PASSWORD_CHARS 11
#define MAX_PASSWORD_BYTES 256

/* LibTomCrypt in the Dropbear build is configured to use these allocator hooks. */
void *m_malloc(size_t n) { return malloc(n); }
void *m_calloc(size_t n, size_t size) { return calloc(n, size); }
void m_burn(void *data, unsigned int len) {
    volatile unsigned char *p = (volatile unsigned char *)data;
    while (len--) *p++ = 0;
}

static int read_secret(int tty, const char *prompt, unsigned char *out, size_t cap,
                       size_t *outlen) {
    struct termios oldt, newt;
    size_t n = 0;
    unsigned char ch;
    ssize_t r;
    if (tcgetattr(tty, &oldt) != 0) return 0;
    newt = oldt;
    newt.c_lflag &= (tcflag_t)~ECHO;
    if (tcsetattr(tty, TCSAFLUSH, &newt) != 0) return 0;
    (void)write(tty, prompt, strlen(prompt));
    while (n < cap) {
        r = read(tty, &ch, 1);
        if (r != 1) break;
        if (ch == '\n' || ch == '\r') break;
        if (ch == 0 || ch == 0x7f || ch == 0x08) {
            if (n > 0) n--;
            continue;
        }
        out[n++] = ch;
    }
    (void)tcsetattr(tty, TCSAFLUSH, &oldt);
    (void)write(tty, "\n", 1);
    if (r != 1 || n == cap) return 0;
    *outlen = n;
    return 1;
}

static void to_hex(const unsigned char *src, size_t n, char *dst) {
    static const char hex[] = "0123456789abcdef";
    size_t i;
    for (i = 0; i < n; i++) {
        dst[i * 2] = hex[src[i] >> 4];
        dst[i * 2 + 1] = hex[src[i] & 15];
    }
    dst[n * 2] = '\0';
}

/* Count Unicode scalar values in a well-formed UTF-8 password. */
static int utf8_character_count(const unsigned char *s, size_t len, size_t *count) {
    size_t i = 0, n = 0;
    while (i < len) {
        unsigned char c = s[i];
        if (c >= 0x01 && c <= 0x7f) {
            i++;
        } else if (c >= 0xc2 && c <= 0xdf) {
            if (i + 1 >= len || (s[i + 1] & 0xc0) != 0x80) return 0;
            i += 2;
        } else if (c >= 0xe0 && c <= 0xef) {
            unsigned char c1, c2;
            if (i + 2 >= len) return 0;
            c1 = s[i + 1]; c2 = s[i + 2];
            if ((c2 & 0xc0) != 0x80 ||
                (c == 0xe0 ? (c1 < 0xa0 || c1 > 0xbf) :
                 c == 0xed ? (c1 < 0x80 || c1 > 0x9f) :
                             (c1 & 0xc0) != 0x80)) return 0;
            i += 3;
        } else if (c >= 0xf0 && c <= 0xf4) {
            unsigned char c1, c2, c3;
            if (i + 3 >= len) return 0;
            c1 = s[i + 1]; c2 = s[i + 2]; c3 = s[i + 3];
            if ((c2 & 0xc0) != 0x80 || (c3 & 0xc0) != 0x80 ||
                (c == 0xf0 ? (c1 < 0x90 || c1 > 0xbf) :
                 c == 0xf4 ? (c1 < 0x80 || c1 > 0x8f) :
                             (c1 & 0xc0) != 0x80)) return 0;
            i += 4;
        } else {
            return 0;
        }
        n++;
    }
    *count = n;
    return 1;
}

int main(void) {
    int tty = open("/dev/tty", O_RDWR | O_CLOEXEC);
    int randomfd = -1, hash_idx;
    unsigned char first[MAX_PASSWORD_BYTES + 1] = {0};
    unsigned char second[MAX_PASSWORD_BYTES + 1] = {0};
    unsigned char salt[16], hash[32];
    unsigned long hashlen = sizeof(hash);
    size_t firstlen = 0, secondlen = 0;
    size_t characters = 0;
    char salt_hex[sizeof(salt) * 2 + 1], hash_hex[sizeof(hash) * 2 + 1];
    ssize_t got;
    size_t i;
    unsigned char diff = 0;
    int result = 1;

    if (tty < 0) {
        fprintf(stderr, "guamp-ssh-password: precisa de um terminal interativo\n");
        goto done;
    }
    if (geteuid() != 0) {
        fprintf(stderr, "guamp-ssh-password: execute como root via su\n");
        goto done;
    }
    if (!read_secret(tty, "Nova senha SSH para root: ", first, MAX_PASSWORD_BYTES, &firstlen) ||
        !read_secret(tty, "Repita a senha SSH: ", second, MAX_PASSWORD_BYTES, &secondlen)) {
        fprintf(stderr, "guamp-ssh-password: falha ao ler senha\n");
        goto done;
    }
    if (!utf8_character_count(first, firstlen, &characters)) {
        fprintf(stderr, "guamp-ssh-password: use uma senha UTF-8 válida\n");
        goto done;
    }
    if (characters < MIN_PASSWORD_CHARS || firstlen > MAX_PASSWORD_BYTES) {
        fprintf(stderr, "guamp-ssh-password: use ao menos 11 caracteres (máximo 256 bytes)\n");
        goto done;
    }
    if (firstlen != secondlen) {
        fprintf(stderr, "guamp-ssh-password: as senhas não coincidem\n");
        goto done;
    }
    for (i = 0; i < firstlen; i++) diff |= first[i] ^ second[i];
    if (diff != 0) {
        fprintf(stderr, "guamp-ssh-password: as senhas não coincidem\n");
        goto done;
    }
    randomfd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
    if (randomfd < 0) goto crypto_error;
    got = read(randomfd, salt, sizeof(salt));
    close(randomfd);
    randomfd = -1;
    if (got != (ssize_t)sizeof(salt)) goto crypto_error;
    hash_idx = register_hash(&sha256_desc);
    if (hash_idx < 0) goto crypto_error;
    {
        unsigned char input[20], u[32];
        unsigned int iteration, j;
        memcpy(input, salt, sizeof(salt));
        input[16] = 0; input[17] = 0; input[18] = 0; input[19] = 1;
        hashlen = sizeof(u);
        if (hmac_memory(hash_idx, first, firstlen, input, sizeof(input), u, &hashlen) != CRYPT_OK || hashlen != sizeof(u))
            goto crypto_error;
        memcpy(hash, u, sizeof(hash));
        for (iteration = 1; iteration < ITERATIONS; iteration++) {
            hashlen = sizeof(u);
            if (hmac_memory(hash_idx, first, firstlen, u, sizeof(u), u, &hashlen) != CRYPT_OK || hashlen != sizeof(u))
                goto crypto_error;
            for (j = 0; j < sizeof(u); j++) hash[j] ^= u[j];
        }
        zeromem(input, sizeof(input));
        zeromem(u, sizeof(u));
    }
    to_hex(salt, sizeof(salt), salt_hex);
    to_hex(hash, sizeof(hash), hash_hex);
    if (printf("v1$%d$%s$%s\n", ITERATIONS, salt_hex, hash_hex) < 0 || fflush(stdout) != 0)
        goto done;
    result = 0;
    goto done;

crypto_error:
    fprintf(stderr, "guamp-ssh-password: erro de entropia ou PBKDF2\n");
done:
    if (randomfd >= 0) close(randomfd);
    if (tty >= 0) close(tty);
    zeromem(first, sizeof(first));
    zeromem(second, sizeof(second));
    zeromem(salt, sizeof(salt));
    zeromem(hash, sizeof(hash));
    zeromem(salt_hex, sizeof(salt_hex));
    zeromem(hash_hex, sizeof(hash_hex));
    return result;
}
