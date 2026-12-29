// Jarvis on an ESP32: relays, and computers that it wakes or whose power button it presses, controlled
// by a server far away. See docs/ESP32.md.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "device.h"
#include "driver/uart.h"
#include "esp_app_desc.h"
#include "esp_mac.h"
#include "esp_rom_sys.h"
#include "esp_system.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "network.h"
#include "nvs_flash.h"
#include "sdkconfig.h"
#include "server.h"
#include "settings.h"
#include "soc/soc_caps.h"
#if SOC_USB_SERIAL_JTAG_SUPPORTED
#include "driver/usb_serial_jtag.h"
#endif

#define CABLE UART_NUM_0
#define LINE 6144

static settings_t settings;
static bool ready;

// tell answers at the cable, whichever kind the board has. The mark separates answers from the log.
static void tell(cJSON *o)
{
    char *raw = cJSON_PrintUnformatted(o);
    cJSON_Delete(o);
    if (raw == NULL) {
        return;
    }
    size_t n = strlen(raw) + 4;
    char *line = malloc(n + 1);
    if (line != NULL) {
        snprintf(line, n + 1, "\n@%s\r\n", raw);
        uart_write_bytes(CABLE, line, n);
#if SOC_USB_SERIAL_JTAG_SUPPORTED
        usb_serial_jtag_write_bytes(line, n, pdMS_TO_TICKS(200));
#endif
        free(line);
    }
    free(raw);
}

static int listen(char *to, size_t room)
{
    int n = uart_read_bytes(CABLE, to, room, pdMS_TO_TICKS(20));
#if SOC_USB_SERIAL_JTAG_SUPPORTED
    if (n <= 0) {
        n = usb_serial_jtag_read_bytes(to, room, pdMS_TO_TICKS(20));
    }
#endif
    return n;
}

static void answer(bool ok, const char *problem)
{
    cJSON *o = cJSON_CreateObject();
    cJSON_AddBoolToObject(o, "ok", ok);
    if (!ok) {
        cJSON_AddStringToObject(o, "error", problem);
    }
    tell(o);
}

// status tells everything but the credentials.
static void status(void)
{
    cJSON *o = cJSON_CreateObject();
    cJSON_AddBoolToObject(o, "ok", true);
    cJSON_AddStringToObject(o, "firmware", "jarvis-esp32");
    cJSON_AddStringToObject(o, "version", esp_app_get_description()->version);
    cJSON_AddStringToObject(o, "chip", CONFIG_IDF_TARGET);
    uint8_t mac[6] = {0};
    char id[7];
    esp_efuse_mac_get_default(mac);
    snprintf(id, sizeof id, "%02x%02x%02x", mac[3], mac[4], mac[5]);
    cJSON_AddStringToObject(o, "id", id);
    cJSON_AddBoolToObject(o, "ready", ready);
    cJSON_AddNumberToObject(o, "free_memory", esp_get_free_heap_size());
    if (ready) {
        cJSON_AddStringToObject(o, "network", network_state());
        cJSON_AddStringToObject(o, "server", server_state());
        cJSON *names = cJSON_AddArrayToObject(o, "devices");
        for (int i = 0; i < settings.count; i++) {
            cJSON_AddItemToArray(names, cJSON_CreateString(settings.devices[i].name));
        }
    }
    tell(o);
}

static void restart(void)
{
    vTaskDelay(pdMS_TO_TICKS(300)); // the answer is still leaving
#if CONFIG_JARVIS_EMULATOR
    esp_rom_software_reset_system(); // the other way leaves the timers of the emulator running, and it crashes
#else
    esp_restart();
#endif
}

static void obey(const char *line)
{
    char problem[160];
    if (strcmp(line, "status") == 0) {
        status();
    } else if (strcmp(line, "erase") == 0) {
        bool ok = settings_save(NULL);
        answer(ok, "the flash could not be written");
        if (ok) {
            restart();
        }
    } else if (strncmp(line, "set ", 4) == 0) {
        settings_t *new = malloc(sizeof *new); // the ones in use stay as they are until the restart
        if (new == NULL) {
            answer(false, "no memory left");
            return;
        }
        bool ok = settings_parse(line + 4, new, problem, sizeof problem);
        free(new);
        if (ok && !settings_save(line + 4)) {
            ok = false;
            strcpy(problem, "the flash could not be written");
        }
        answer(ok, problem);
        if (ok) {
            restart();
        }
    } else if (line[0] != 0) {
        answer(false, "the commands are: status, set JSON, erase");
    }
}

static void serve(void *unused) { server_run(&settings); }

void app_main(void)
{
    esp_err_t err = nvs_flash_init();
    if (err == ESP_ERR_NVS_NO_FREE_PAGES || err == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        err = nvs_flash_init();
    }
    ESP_ERROR_CHECK(err);
    // A whole line fits, because the network may keep the only processor of some chips busy meanwhile.
    ESP_ERROR_CHECK(uart_driver_install(CABLE, LINE, 0, 0, NULL, 0));
#if SOC_USB_SERIAL_JTAG_SUPPORTED
    usb_serial_jtag_driver_config_t usb = {.rx_buffer_size = LINE, .tx_buffer_size = 1024};
    ESP_ERROR_CHECK(usb_serial_jtag_driver_install(&usb));
#endif
    ready = settings_load(&settings);
    if (ready) {
        devices_start(&settings);
        network_start(&settings);
        configASSERT(xTaskCreate(serve, "server", 8192, NULL, 5, NULL) == pdPASS);
    }
    status();
    static char line[LINE];
    size_t n = 0;
    bool overflow = false;
    for (;;) {
        char in[128];
        int got = listen(in, sizeof in);
        for (int i = 0; i < got; i++) {
            if (in[i] == '\n' || in[i] == '\r') {
                line[n] = 0;
                if (overflow) {
                    answer(false, "the line is too long");
                } else {
                    obey(line);
                }
                n = 0;
                overflow = false;
            } else if (n < sizeof line - 1) {
                line[n++] = in[i];
            } else {
                overflow = true;
            }
        }
    }
}
