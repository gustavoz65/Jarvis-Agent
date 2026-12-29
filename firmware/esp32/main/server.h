// The gateway protocol of docs/architecture/DEVICE_PROTOCOL.md. The board only makes calls; nobody can
// connect to it.
#pragma once

#include "settings.h"

// server_run announces the devices and executes the commands of the server. It does not return.
void server_run(const settings_t *s);

// server_state describes the conversation with the server for whoever is at the cable.
const char *server_state(void);
