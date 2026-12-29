idf_component_register(
    SRCS main.c settings.c device.c network.c server.c
    PRIV_REQUIRES json nvs_flash esp_http_client esp-tls mbedtls esp_wifi esp_eth esp_netif esp_event esp_timer
                  esp_driver_gpio esp_driver_uart esp_driver_usb_serial_jtag esp_app_format lwip)
