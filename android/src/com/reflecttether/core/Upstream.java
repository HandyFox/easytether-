package com.reflecttether.core;

import java.net.InetAddress;

/** What the relay needs to know about the phone it runs on. */
public interface Upstream {
    /** DNS servers of the phone's current connection, best first. */
    InetAddress[] dnsServers();

    /** One-line JSON describing the phone. Wi-Fi details are included only for trusted (USB) callers. */
    String info(boolean trusted);

    /** Lets tests redirect an address. Phones return it unchanged. */
    InetAddress map(InetAddress address);
}
