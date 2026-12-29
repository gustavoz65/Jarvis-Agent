// The settings of this board. They arrive by the USB cable as one line of JSON and stay in the flash.
#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#include "cJSON.h"

#define MAX_DEVICES 16
#define NO_PIN (-1)

typedef enum { RELAY, COMPUTER } kind_t;

typedef struct {
    char name[101];
    kind_t kind;
    int pin;         // of the relay, or of the power button of a computer; NO_PIN without one
    bool active_low; // the pin is on when its level is 0
    int sense;       // an input that is 1 while the device has power; NO_PIN without one
    uint8_t mac[6];  // of a computer
    bool wakes;      // it has a MAC, so Wake-on-LAN can turn it on
    char broadcast[16];
    uint16_t broadcast_port;
    char probe[16]; // an address of a computer that answers while it is on; empty without one
    uint16_t probe_port;
} device_t;

typedef struct {
    char ssid[33];
    char password[65];
    char server[129]; // without a slash at the end
    char token[129];
    char ca[2049]; // PEM of a private certificate authority; empty for the public ones
    device_t devices[MAX_DEVICES];
    int count;
} settings_t;

// settings_parse fills s, or writes what is wrong to problem.
bool settings_parse(const char *json, settings_t *s, char *problem, size_t size);

// settings_load returns false when the board was never set up.
bool settings_load(settings_t *s);

// settings_save stores a line that settings_parse accepted. NULL erases it.
bool settings_save(const char *json);
