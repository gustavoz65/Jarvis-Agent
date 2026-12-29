#pragma once

#include "settings.h"

// network_start connects, and connects again whenever the connection drops.
void network_start(const settings_t *s);

// network_wait returns when the board has an address.
void network_wait(void);

// network_state describes the connection for whoever is at the cable.
const char *network_state(void);
