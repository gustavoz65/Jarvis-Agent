// What the board controls. Every action ends with what was observed, not with what was sent.
#pragma once

#include "settings.h"

typedef enum { QUERY, TURN_ON, TURN_OFF, POWER_ON, SHUTDOWN, ACTIONS } action_t;

typedef struct {
    const char *status; // succeeded, failed or unknown
    const char *state;  // on, off or unknown
    char detail[160];
} report_t;

extern const char *const action_names[ACTIONS];

// devices_start prepares the pins, with everything off.
void devices_start(const settings_t *s);

// device_can says whether a device offers an action.
bool device_can(const device_t *d, action_t a);

// device_do blocks until the result was observed, for less than the limit of the server.
void device_do(int index, action_t a, report_t *r);
