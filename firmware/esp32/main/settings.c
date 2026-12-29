#include "settings.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "driver/gpio.h"
#include "esp_private/esp_gpio_reserve.h"
#include "lwip/sockets.h"
#include "nvs.h"
#include "mbedtls/x509_crt.h"
#include "sdkconfig.h"
#include "soc/uart_pins.h"

#define SPACE "jarvis"
#define KEY "settings"

#if CONFIG_IDF_TARGET_ESP32C3
#define USB_MINUS 18
#define USB_PLUS 19
#elif CONFIG_IDF_TARGET_ESP32S3
#define USB_MINUS 19
#define USB_PLUS 20
#else
#define USB_MINUS NO_PIN
#define USB_PLUS NO_PIN
#endif

#define REJECT(...)                              \
    do {                                         \
        snprintf(problem, size, __VA_ARGS__);    \
        return false;                            \
    } while (0)

// text copies a string that fits. A missing one is only accepted when it is optional.
static bool text(const cJSON *o, const char *key, char *to, size_t room, bool optional)
{
    const cJSON *v = cJSON_GetObjectItemCaseSensitive(o, key);
    to[0] = 0;
    if (v == NULL) {
        return optional;
    }
    if (!cJSON_IsString(v) || strlen(v->valuestring) >= room || (!optional && v->valuestring[0] == 0)) {
        return false;
    }
    strcpy(to, v->valuestring);
    return true;
}

static bool pin(const cJSON *o, const char *key, bool output, uint64_t *used, int *to)
{
    const cJSON *v = cJSON_GetObjectItemCaseSensitive(o, key);
    *to = NO_PIN;
    if (v == NULL) {
        return true;
    }
    if (!cJSON_IsNumber(v) || v->valueint < 0 || v->valueint >= GPIO_NUM_MAX) {
        return false;
    }
    int n = v->valueint;
    uint64_t mask = 1ULL << n;
    if (!GPIO_IS_VALID_GPIO(n) || (output && !GPIO_IS_VALID_OUTPUT_GPIO(n)) || esp_gpio_is_reserved(mask) || (*used & mask)) {
        return false;
    }
    if (n == U0TXD_GPIO_NUM || n == U0RXD_GPIO_NUM || n == USB_MINUS || n == USB_PLUS) { // the cable
        return false;
    }
    *used |= mask;
    *to = n;
    return true;
}

// address reads "192.168.0.10:22". It must be a number of the local network, so that a mistake does not
// send anything to the internet.
static bool address(const char *in, char *host, size_t room, uint16_t *port)
{
    const char *colon = strchr(in, ':');
    char *end;
    if (colon == NULL || (size_t)(colon - in) >= room) {
        return false;
    }
    long n = strtol(colon + 1, &end, 10);
    if (*end != 0 || n < 1 || n > 65535) {
        return false;
    }
    memcpy(host, in, colon - in);
    host[colon - in] = 0;
    *port = n;
    struct in_addr ip;
    return inet_pton(AF_INET, host, &ip) == 1;
}

static bool private_ip(const char *host)
{
    struct in_addr ip;
    if (inet_pton(AF_INET, host, &ip) != 1) {
        return false;
    }
    uint32_t n = ntohl(ip.s_addr);
    return n >> 24 == 10 || n >> 20 == 0xac1 || n >> 16 == 0xc0a8 || n >> 16 == 0xa9fe;
}

// server_allowed wants HTTPS, because the token travels in every request. Plain HTTP is only for an
// address of the local network.
static bool server_allowed(char *url)
{
    size_t n = strlen(url);
    while (n > 0 && url[n - 1] == '/') {
        url[--n] = 0;
    }
    if (strncmp(url, "https://", 8) == 0) {
        return url[8] != 0 && strpbrk(url, " @?#") == NULL;
    }
    if (strncmp(url, "http://", 7) != 0) {
        return false;
    }
    char host[65];
    size_t length = strcspn(url + 7, ":/");
    if (length >= sizeof host) {
        return false;
    }
    memcpy(host, url + 7, length);
    host[length] = 0;
    return private_ip(host);
}

static bool device(const cJSON *o, device_t *d, uint64_t *used, char *problem, size_t size)
{
    char word[32];
    if (!text(o, "name", d->name, sizeof d->name, false)) {
        REJECT("a device needs a name of up to %d bytes", (int)sizeof d->name - 1);
    }
    if (!text(o, "type", word, sizeof word, false) || (strcmp(word, "relay") != 0 && strcmp(word, "computer") != 0)) {
        REJECT("%s: the type is relay or computer", d->name);
    }
    d->kind = word[0] == 'r' ? RELAY : COMPUTER;
    d->active_low = cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(o, "active_low"));
    if (!pin(o, "pin", true, used, &d->pin) || !pin(o, "sense", false, used, &d->sense)) {
        REJECT("%s: a pin does not exist on this chip, cannot do that, or is already used", d->name);
    }
    if (d->kind == RELAY) {
        if (d->pin == NO_PIN) {
            REJECT("%s: a relay needs its pin", d->name);
        }
        return true;
    }
    if (!text(o, "mac", word, sizeof word, true)) {
        REJECT("%s: the mac is a text", d->name);
    }
    if (word[0] != 0) {
        char rest;
        uint8_t *m = d->mac;
        if (sscanf(word, "%hhx:%hhx:%hhx:%hhx:%hhx:%hhx%c", &m[0], &m[1], &m[2], &m[3], &m[4], &m[5], &rest) != 6) {
            REJECT("%s: the mac looks like aa:bb:cc:dd:ee:ff", d->name);
        }
        d->wakes = true;
    }
    if (!text(o, "broadcast", word, sizeof word, true)) {
        REJECT("%s: the broadcast is a text", d->name);
    }
    if (!address(word[0] != 0 ? word : "255.255.255.255:9", d->broadcast, sizeof d->broadcast, &d->broadcast_port) ||
        (strcmp(d->broadcast, "255.255.255.255") != 0 && !private_ip(d->broadcast))) {
        REJECT("%s: the broadcast looks like 192.168.0.255:9", d->name);
    }
    if (!text(o, "probe", word, sizeof word, true)) {
        REJECT("%s: the probe is a text", d->name);
    }
    if (word[0] != 0 && (!address(word, d->probe, sizeof d->probe, &d->probe_port) || !private_ip(d->probe))) {
        REJECT("%s: the probe looks like 192.168.0.10:22", d->name);
    }
    if (d->sense == NO_PIN && d->probe[0] == 0) {
        REJECT("%s: without a sense pin or a probe nobody can tell whether it is on", d->name);
    }
    return true;
}

static bool certificate(const char *pem)
{
    mbedtls_x509_crt c;
    mbedtls_x509_crt_init(&c);
    bool ok = mbedtls_x509_crt_parse(&c, (const unsigned char *)pem, strlen(pem) + 1) == 0;
    mbedtls_x509_crt_free(&c);
    return ok;
}

static bool fill(const cJSON *root, settings_t *s, char *problem, size_t size)
{
    memset(s, 0, sizeof *s);
    const cJSON *wifi = cJSON_GetObjectItemCaseSensitive(root, "wifi");
    if (!text(wifi, "ssid", s->ssid, sizeof s->ssid, false) || !text(wifi, "password", s->password, sizeof s->password, true)) {
        REJECT("the network needs a name of up to 32 bytes and a password of up to 64");
    }
    if (!text(root, "server", s->server, sizeof s->server, false) || !server_allowed(s->server)) {
        REJECT("the server is an https address, or http with an IP of the local network");
    }
    if (!text(root, "token", s->token, sizeof s->token, false) || strncmp(s->token, "jvg_", 4) != 0) {
        REJECT("the token of a gateway starts with jvg_");
    }
    if (!text(root, "ca", s->ca, sizeof s->ca, true) || (s->ca[0] != 0 && !certificate(s->ca))) {
        REJECT("the ca is a certificate in PEM of up to %d bytes", (int)sizeof s->ca - 1);
    }
    const cJSON *list = cJSON_GetObjectItemCaseSensitive(root, "devices");
    int n = cJSON_GetArraySize(list);
    if (!cJSON_IsArray(list) || n < 1 || n > MAX_DEVICES) {
        REJECT("the list has 1 to %d devices", MAX_DEVICES);
    }
    uint64_t used = 0;
    const cJSON *o;
    cJSON_ArrayForEach(o, list)
    {
        device_t *d = &s->devices[s->count];
        if (!device(o, d, &used, problem, size)) {
            return false;
        }
        for (int i = 0; i < s->count; i++) {
            if (strcmp(s->devices[i].name, d->name) == 0) {
                REJECT("two devices are named %s", d->name);
            }
        }
        s->count++;
    }
    return true;
}

bool settings_parse(const char *json, settings_t *s, char *problem, size_t size)
{
    cJSON *root = cJSON_Parse(json);
    if (root == NULL) {
        REJECT("it is not JSON");
    }
    bool ok = fill(root, s, problem, size);
    cJSON_Delete(root);
    return ok;
}

bool settings_load(settings_t *s)
{
    nvs_handle_t h;
    if (nvs_open(SPACE, NVS_READONLY, &h) != ESP_OK) {
        return false;
    }
    size_t n = 0;
    char *json = NULL;
    bool ok = nvs_get_blob(h, KEY, NULL, &n) == ESP_OK && (json = malloc(n)) != NULL && nvs_get_blob(h, KEY, json, &n) == ESP_OK;
    nvs_close(h);
    char problem[128];
    ok = ok && settings_parse(json, s, problem, sizeof problem);
    free(json);
    return ok;
}

bool settings_save(const char *json)
{
    nvs_handle_t h;
    if (nvs_open(SPACE, NVS_READWRITE, &h) != ESP_OK) {
        return false;
    }
    esp_err_t err = json == NULL ? nvs_erase_all(h) : nvs_set_blob(h, KEY, json, strlen(json) + 1);
    if (err == ESP_OK) {
        err = nvs_commit(h);
    }
    nvs_close(h);
    return err == ESP_OK;
}
