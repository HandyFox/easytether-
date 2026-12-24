package com.reflecttether;

/** What the service is doing, for the screen to show. */
final class ShareState {
    static volatile boolean running;
    static volatile String ssid;
    static volatile String pass;
    /** What stops Wi-Fi Direct from working, in words for the person, or null. */
    static volatile String wifiProblem;
    static volatile boolean usbReady;
    static volatile boolean online;
    static volatile boolean onWifi;
    static volatile long bytes;
    static volatile int connections;

    private ShareState() {}
}
