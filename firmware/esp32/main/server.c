#include "server.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "device.h"
#include "esp_app_desc.h"
#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "esp_random.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"
#include "network.h"

#define POLL_S 25
#define TIMEOUT_MS ((POLL_S + 20) * 1000)
#define MAX_RUNNING 8
#define MAX_PAUSE_MS 30000
#define REPORT_TRIES 25 // about ten minutes
#define UNREACHABLE 0

typedef struct {
    char id[40];
    long long token;
    int device;
    action_t action;
    report_t report;
} job_t;

static const settings_t *board;
static esp_http_client_handle_t client;
static QueueHandle_t finished;
static char instance[33];
static char answer[512]; // nothing the server says to a gateway is longer
static int answer_length;
static char state[64] = "not reached yet";

const char *server_state(void) { return state; }

static esp_err_t receive(esp_http_client_event_t *e)
{
    if (e->event_id == HTTP_EVENT_ON_DATA) {
        int n = e->data_len;
        if (n > (int)sizeof answer - 1 - answer_length) {
            n = sizeof answer - 1 - answer_length;
        }
        memcpy(answer + answer_length, e->data, n);
        answer_length += n;
        answer[answer_length] = 0;
    }
    return ESP_OK;
}

// call returns the status of the answer, or UNREACHABLE. It takes the body and frees it.
static int call(esp_http_client_method_t method, const char *path, cJSON *body)
{
    char url[256];
    snprintf(url, sizeof url, "%s%s", board->server, path);
    char *raw = cJSON_PrintUnformatted(body);
    cJSON_Delete(body);
    if (raw == NULL) {
        strcpy(state, "out of memory");
        return UNREACHABLE;
    }
    answer[answer_length = 0] = 0;
    esp_http_client_set_url(client, url);
    esp_http_client_set_method(client, method);
    esp_http_client_set_header(client, "Content-Type", "application/json");
    esp_http_client_set_post_field(client, raw, strlen(raw));
    esp_err_t err = esp_http_client_perform(client);
    int status = esp_http_client_get_status_code(client);
    if (err != ESP_OK) {
        esp_http_client_close(client); // a broken connection is not used again
    }
    // The library calls a refused token an error, because it knows no other way to sign in.
    if (err != ESP_OK && status != 401) {
        status = UNREACHABLE;
        snprintf(state, sizeof state, "unreachable: %s", esp_err_to_name(err));
    } else if (status / 100 == 2) {
        strcpy(state, "online");
    } else {
        snprintf(state, sizeof state, "answered %d", status);
    }
    esp_http_client_set_post_field(client, NULL, 0);
    free(raw);
    return status;
}

// passing says whether the same call may work later.
static bool passing(int status) { return status == UNREACHABLE || status == 429 || status == 408 || status >= 500; }

// insist repeats f with growing pauses while it fails for a reason that may pass.
static int insist(int (*f)(void *), void *arg, int tries)
{
    int pause = 1000;
    for (int i = 1;; i++) {
        network_wait();
        int status = f(arg);
        if (!passing(status) || i == tries) {
            return status;
        }
        vTaskDelay(pdMS_TO_TICKS(pause + esp_random() % 500));
        pause = pause * 2 > MAX_PAUSE_MS ? MAX_PAUSE_MS : pause * 2;
    }
}

static int announce(void *unused)
{
    cJSON *body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "instance_id", instance);
    cJSON_AddStringToObject(body, "boot_id", "");
    char version[48];
    snprintf(version, sizeof version, "esp32 %s", esp_app_get_description()->version);
    cJSON_AddStringToObject(body, "version", version);
    cJSON *list = cJSON_AddArrayToObject(body, "devices");
    for (int i = 0; i < board->count; i++) {
        const device_t *d = &board->devices[i];
        cJSON *o = cJSON_CreateObject();
        cJSON_AddItemToArray(list, o);
        cJSON_AddStringToObject(o, "name", d->name);
        cJSON_AddStringToObject(o, "kind", d->kind == RELAY ? "switch" : "computer");
        cJSON *actions = cJSON_AddArrayToObject(o, "actions");
        for (action_t a = 0; a < ACTIONS; a++) {
            if (device_can(d, a)) {
                cJSON_AddItemToArray(actions, cJSON_CreateString(action_names[a]));
            }
        }
    }
    return call(HTTP_METHOD_PUT, "/v1/gateway", body);
}

static int lease(int wait_s)
{
    cJSON *body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "instance_id", instance);
    cJSON_AddNumberToObject(body, "wait_seconds", wait_s);
    return call(HTTP_METHOD_POST, "/v1/gateway/lease", body);
}

static int command(const job_t *j, const char *what, cJSON *body)
{
    char path[96];
    snprintf(path, sizeof path, "/v1/gateway/commands/%s/%s", j->id, what);
    // A double carries every token exactly up to 2^53.
    cJSON_AddNumberToObject(body, "token", (double)j->token);
    return call(HTTP_METHOD_POST, path, body);
}

static int deliver(void *arg)
{
    const job_t *j = arg;
    cJSON *body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "status", j->report.status);
    cJSON_AddStringToObject(body, "state", j->report.state);
    cJSON_AddStringToObject(body, "detail", j->report.detail);
    return command(j, "result", body);
}

static void work(void *arg)
{
    job_t *j = arg;
    device_do(j->device, j->action, &j->report);
    xQueueSend(finished, &j, portMAX_DELAY);
    vTaskDelete(NULL);
}

// understand reads the command in the answer. Only what the settings of this board offer is accepted.
static bool understand(job_t *j)
{
    cJSON *o = cJSON_Parse(answer);
    const cJSON *id = cJSON_GetObjectItemCaseSensitive(o, "id"), *token = cJSON_GetObjectItemCaseSensitive(o, "token");
    const cJSON *name = cJSON_GetObjectItemCaseSensitive(o, "device"), *action = cJSON_GetObjectItemCaseSensitive(o, "action");
    bool ok = cJSON_IsString(id) && strlen(id->valuestring) == 36 && strspn(id->valuestring, "0123456789abcdef-") == 36 &&
              cJSON_IsNumber(token) && cJSON_IsString(name) && cJSON_IsString(action);
    if (ok) {
        strcpy(j->id, id->valuestring);
        j->token = (long long)token->valuedouble;
        j->device = -1;
        for (int i = 0; i < board->count; i++) {
            for (action_t a = 0; a < ACTIONS; a++) {
                if (strcmp(board->devices[i].name, name->valuestring) == 0 && strcmp(action_names[a], action->valuestring) == 0 &&
                    device_can(&board->devices[i], a)) {
                    j->device = i;
                    j->action = a;
                }
            }
        }
    }
    cJSON_Delete(o);
    return ok;
}

// take starts the command in the answer. It returns whether somebody is working on it.
static bool take(void)
{
    job_t *j = calloc(1, sizeof *j);
    if (j == NULL || !understand(j)) {
        free(j);
        return false;
    }
    if (j->device < 0) {
        j->report = (report_t){.status = "failed", .state = "unknown", .detail = "this board does not offer that"};
        insist(deliver, j, REPORT_TRIES);
    } else if (command(j, "start", cJSON_CreateObject()) / 100 != 2) {
        // Until the server agrees, the command may have expired or belong to somebody else.
    } else if (xTaskCreate(work, "command", 4096, j, 5, NULL) == pdPASS) {
        return true;
    } else {
        j->report = (report_t){.status = "failed", .state = "unknown", .detail = "the board has no memory left"};
        insist(deliver, j, REPORT_TRIES);
    }
    free(j);
    return false;
}

static void serve(void)
{
    int running = 0;
    int pause = 1000;
    bool well = true;
    for (;;) {
        job_t *j;
        // While something runs, the results matter more than waiting for the next command.
        while (running > 0 && xQueueReceive(finished, &j, pdMS_TO_TICKS(1000)) == pdTRUE) {
            insist(deliver, j, REPORT_TRIES);
            free(j);
            running--;
        }
        if (running == MAX_RUNNING) {
            continue;
        }
        network_wait();
        // After a failure, a call that does not wait tells soon that the server is back.
        int status = lease(running > 0 || !well ? 0 : POLL_S);
        well = status / 100 == 2;
        if (status == 200 && take()) {
            running++;
        }
        if (well) {
            pause = 1000;
        } else if (passing(status)) {
            vTaskDelay(pdMS_TO_TICKS(pause + esp_random() % 500));
            pause = pause * 2 > MAX_PAUSE_MS ? MAX_PAUSE_MS : pause * 2;
        } else if (running == 0) {
            return; // the token was revoked, or another board announced itself with it
        }
    }
}

void server_run(const settings_t *s)
{
    board = s;
    for (int i = 0; i < 4; i++) {
        snprintf(instance + i * 8, 9, "%08x", (unsigned)esp_random());
    }
    finished = xQueueCreate(MAX_RUNNING, sizeof(job_t *));
    configASSERT(finished);
    esp_http_client_config_t config = {.url = s->server,
                                       .timeout_ms = TIMEOUT_MS,
                                       .event_handler = receive,
                                       .disable_auto_redirect = true, // the token is only for this server
                                       .buffer_size_tx = 1024,
                                       .keep_alive_enable = true};
    if (s->ca[0] != 0) {
        config.cert_pem = s->ca;
    } else {
        config.crt_bundle_attach = esp_crt_bundle_attach;
    }
    client = esp_http_client_init(&config);
    configASSERT(client);
    static char authorization[sizeof s->token + 8];
    snprintf(authorization, sizeof authorization, "Bearer %s", s->token);
    esp_http_client_set_header(client, "Authorization", authorization);
    for (;;) {
        if (insist(announce, NULL, 0) / 100 == 2) {
            serve();
        }
        if (strcmp(state, "answered 409") == 0) {
            strcpy(state, "another device uses this token");
        } else if (strcmp(state, "answered 401") == 0) {
            strcpy(state, "token refused");
        }
        // Two boards with one token would take it from each other forever, so this one gives up.
        vTaskDelay(portMAX_DELAY);
    }
}
