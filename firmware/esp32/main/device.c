#include "device.h"

#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>

#include "driver/gpio.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"
#include "freertos/task.h"
#include "lwip/sockets.h"
#include "sdkconfig.h"

#define SECOND 1000000LL
#define PATIENCE (120 * SECOND) // for a computer to turn on or off; the server gives a command 180 s
#define TURN_MS 30000           // for another command of the same device to end
#define PRESS_MS 300            // a press of 4 s would cut the power
#define PROBE_S 2
#define RESEND (10 * SECOND)

const char *const action_names[ACTIONS] = {"status", "turn_on", "turn_off", "power_on", "shutdown"};

typedef enum { OFF, ON, UNKNOWN } state_t;

static const char *const state_names[] = {"off", "on", "unknown"};

static const settings_t *board;
static SemaphoreHandle_t turns[MAX_DEVICES]; // two presses of the same button would undo each other

static void pause_ms(int ms) { vTaskDelay(pdMS_TO_TICKS(ms)); }

static void end(report_t *r, const char *status, state_t s, const char *format, ...)
{
    va_list args;
    va_start(args, format);
    r->status = status;
    r->state = state_names[s];
    vsnprintf(r->detail, sizeof r->detail, format, args);
    va_end(args);
}

#if CONFIG_JARVIS_EMULATOR
static uint64_t driven; // the emulator has no pins, so what goes out is what comes in
#endif

static void drive(const device_t *d, bool on)
{
    bool high = on != d->active_low;
    gpio_set_level(d->pin, high);
#if CONFIG_JARVIS_EMULATOR
    driven = high ? driven | BIT64(d->pin) : driven & ~BIT64(d->pin);
#endif
}

static int level(int pin)
{
#if CONFIG_JARVIS_EMULATOR
    return (driven & BIT64(pin)) != 0;
#else
    return gpio_get_level(pin);
#endif
}

void devices_start(const settings_t *s)
{
    board = s;
    for (int i = 0; i < s->count; i++) {
        const device_t *d = &s->devices[i];
        turns[i] = xSemaphoreCreateMutex();
        configASSERT(turns[i]);
        if (d->pin != NO_PIN) {
            gpio_reset_pin(d->pin);
            drive(d, false); // before it becomes an output, so that nothing clicks
            gpio_set_direction(d->pin, GPIO_MODE_INPUT_OUTPUT);
        }
        if (d->sense != NO_PIN) {
            gpio_reset_pin(d->sense);
            gpio_set_direction(d->sense, GPIO_MODE_INPUT);
            if (GPIO_IS_VALID_OUTPUT_GPIO(d->sense)) { // the others have no resistor inside
                gpio_set_pull_mode(d->sense, GPIO_PULLDOWN_ONLY);
            }
        }
    }
}

bool device_can(const device_t *d, action_t a)
{
    switch (a) {
    case QUERY:
        return true;
    case TURN_ON:
    case TURN_OFF:
        return d->kind == RELAY;
    case POWER_ON:
        return d->kind == COMPUTER && (d->pin != NO_PIN || d->wakes);
    case SHUTDOWN:
        return d->kind == COMPUTER && d->pin != NO_PIN;
    default:
        return false;
    }
}

// steady reads an input for a while. A level that changes proves nothing: the power light of a computer
// that sleeps blinks.
static state_t steady(int pin, int samples, int every_ms)
{
    int high = 0;
    for (int i = 0; i < samples; i++) {
        high += level(pin);
        pause_ms(every_ms);
    }
    return high == samples ? ON : high == 0 ? OFF : UNKNOWN;
}

// probe tries to connect to a service of the computer. Only an accepted connection proves that it is on,
// and only silence says that it is off. A refusal may come from a firewall, so it proves nothing.
static state_t probe(const device_t *d, char *why, size_t size)
{
    struct sockaddr_in to = {.sin_family = AF_INET, .sin_port = htons(d->probe_port)};
    inet_pton(AF_INET, d->probe, &to.sin_addr);
    int s = socket(AF_INET, SOCK_STREAM, 0);
    if (s < 0) {
        snprintf(why, size, "its state could not be checked: %s", strerror(errno));
        return UNKNOWN;
    }
    fcntl(s, F_SETFL, fcntl(s, F_GETFL, 0) | O_NONBLOCK);
    int err = connect(s, (struct sockaddr *)&to, sizeof to) == 0 ? 0 : errno;
    if (err == EINPROGRESS) {
        fd_set ready;
        FD_ZERO(&ready);
        FD_SET(s, &ready);
        struct timeval limit = {.tv_sec = PROBE_S};
        socklen_t n = sizeof err;
        if (select(s + 1, NULL, &ready, NULL, &limit) != 1) {
            err = ETIMEDOUT;
        } else if (getsockopt(s, SOL_SOCKET, SO_ERROR, &err, &n) != 0) {
            err = errno;
        }
    }
    close(s);
    switch (err) {
    case 0:
        snprintf(why, size, "it answers at %s:%d", d->probe, d->probe_port);
        return ON;
    case ETIMEDOUT:
    case EHOSTUNREACH:
    case ECONNABORTED: // what lwIP says when nobody has the address
        snprintf(why, size, "it does not answer at %s:%d", d->probe, d->probe_port);
        return OFF;
    case ECONNREFUSED:
    case ECONNRESET:
        snprintf(why, size, "the connection to %s:%d was refused; choose a service that is always running there", d->probe, d->probe_port);
        return UNKNOWN;
    default:
        snprintf(why, size, "its state could not be checked: %s", strerror(err));
        return UNKNOWN;
    }
}

static state_t look(const device_t *d, char *why, size_t size)
{
    if (d->sense == NO_PIN) {
        return probe(d, why, size);
    }
    state_t s = steady(d->sense, 20, 100);
    snprintf(why, size, "%s", s == ON ? "its power light is on" : s == OFF ? "its power light is off" : "its power light blinks, so it may be asleep");
    return s;
}

// wake sends the packet of Wake-on-LAN: 6 bytes FF and the hardware address 16 times.
static bool wake(const device_t *d)
{
    uint8_t packet[102];
    memset(packet, 0xff, 6);
    for (int i = 0; i < 16; i++) {
        memcpy(packet + 6 + i * 6, d->mac, 6);
    }
    struct sockaddr_in to = {.sin_family = AF_INET, .sin_port = htons(d->broadcast_port)};
    inet_pton(AF_INET, d->broadcast, &to.sin_addr);
    int s = socket(AF_INET, SOCK_DGRAM, 0);
    if (s < 0) {
        return false;
    }
    int yes = 1;
    setsockopt(s, SOL_SOCKET, SO_BROADCAST, &yes, sizeof yes);
    bool sent = sendto(s, packet, sizeof packet, 0, (struct sockaddr *)&to, sizeof to) == sizeof packet;
    close(s);
    return sent;
}

static void press(const device_t *d)
{
    drive(d, true);
    pause_ms(PRESS_MS);
    drive(d, false);
}

static void relay(const device_t *d, action_t a, report_t *r)
{
    if (a != QUERY) {
        drive(d, a == TURN_ON);
        pause_ms(100);
    }
    bool sensor = d->sense != NO_PIN;
    state_t s = steady(sensor ? d->sense : d->pin, 5, 10);
    if (!sensor && s != UNKNOWN && d->active_low) {
        s = s == ON ? OFF : ON;
    }
    if (s == UNKNOWN) {
        end(r, a == QUERY ? "failed" : "unknown", s, "what the pin reads keeps changing");
    } else if (a != QUERY && s != (a == TURN_ON ? ON : OFF)) {
        end(r, "failed", s, "the relay was switched, but %s still says %s", sensor ? "the sensor" : "its pin", state_names[s]);
    } else if (sensor) {
        end(r, "succeeded", s, "the sensor sees it %s", state_names[s]);
    } else {
        end(r, "succeeded", s, "the relay is %s; no sensor sees the device itself", state_names[s]);
    }
}

static void computer(const device_t *d, action_t a, report_t *r)
{
    int64_t started = esp_timer_get_time();
    char why[128];
    state_t s = look(d, why, sizeof why);
    if (a == QUERY) {
        end(r, s == UNKNOWN ? "failed" : "succeeded", s, "%s", why);
        return;
    }
    state_t want = a == POWER_ON ? ON : OFF;
    if (s == want) {
        end(r, "succeeded", s, "it was already %s: %s", state_names[s], why);
        return;
    }
    bool button = d->pin != NO_PIN;
    if (button && s == UNKNOWN) {
        end(r, "failed", s, "the button was not pressed, because it could do the opposite: %s", why);
        return;
    }
    if (button) {
        press(d);
    }
    int64_t sent = -RESEND;
    while (esp_timer_get_time() - started < PATIENCE) {
        if (!button && esp_timer_get_time() - sent >= RESEND) {
            if (!wake(d)) {
                end(r, "failed", s, "the Wake-on-LAN packet could not be sent: %s", strerror(errno));
                return;
            }
            sent = esp_timer_get_time();
        }
        pause_ms(1000);
        s = look(d, why, sizeof why);
        if (s == want) {
            end(r, "succeeded", s, "after %d s %s", (int)((esp_timer_get_time() - started) / SECOND), why);
            return;
        }
    }
    end(r, "failed", s, "%s, but after %d s %s", button ? "its button was pressed" : "the Wake-on-LAN packets were sent", (int)(PATIENCE / SECOND), why);
}

void device_do(int index, action_t a, report_t *r)
{
    const device_t *d = &board->devices[index];
    if (xSemaphoreTake(turns[index], pdMS_TO_TICKS(TURN_MS)) != pdTRUE) {
        end(r, "failed", UNKNOWN, "it is still busy with another command");
        return;
    }
    if (d->kind == RELAY) {
        relay(d, a, r);
    } else {
        computer(d, a, r);
    }
    xSemaphoreGive(turns[index]);
}
