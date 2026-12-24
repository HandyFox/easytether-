package com.reflecttether.core;

import java.io.DataInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.ByteBuffer;
import java.nio.channels.DatagramChannel;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Every UDP conversation of one computer, carried over a single stream.
 *
 * Frame, both ways, big-endian:
 *   u16 length of the rest | u32 flow | u8 address type (1 or 4) | address | u16 port | data
 * The address is the remote end: the destination going out, the sender coming back.
 */
final class UdpMux {
    private static final int MAX_FLOWS = 400;
    private static final long IDLE_MS = 90000;

    private static final class Flow {
        int id;
        DatagramChannel channel;
        volatile long used;
        volatile boolean dns;
    }

    private final Relay relay;
    private final DataInputStream in;
    private final OutputStream out;
    private final Selector selector;
    private final LinkedHashMap<Integer, Flow> flows = new LinkedHashMap<Integer, Flow>(64, 0.75f, true);
    private final List<Flow> joining = new ArrayList<Flow>();
    private volatile boolean done;

    UdpMux(Relay relay, DataInputStream in, OutputStream out) throws IOException {
        this.relay = relay;
        this.in = in;
        this.out = out;
        this.selector = Selector.open();
    }

    void run() throws IOException {
        Thread back = new Thread(new Runnable() {
            public void run() {
                try {
                    receive();
                } catch (IOException ignored) {
                } finally {
                    done = true;
                }
            }
        }, "rt-udp");
        back.start();
        try {
            byte[] frame = new byte[65535];
            while (!done) {
                int len = in.readUnsignedShort();
                in.readFully(frame, 0, len);
                send(frame, len);
                relay.fromComputer.addAndGet(len);
            }
        } finally {
            done = true;
            selector.wakeup();
            try {
                back.join(2000);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            synchronized (flows) {
                for (Flow f : flows.values()) Relay.close(f.channel);
                flows.clear();
            }
            selector.close();
        }
    }

    private void send(byte[] b, int len) throws IOException {
        ByteBuffer frame = ByteBuffer.wrap(b, 0, len);
        int id = frame.getInt();
        byte[] raw = new byte[frame.get() == 1 ? 4 : 16];
        frame.get(raw);
        InetAddress ip = InetAddress.getByAddress(raw);
        int port = frame.getShort() & 0xffff;
        try {
            Flow flow = flow(id);
            if (Relay.isVirtualDns(ip)) {
                flow.dns = true;
                // Ask two servers at once: one slow carrier server should not stall every page.
                InetAddress[] servers = relay.upstream.dnsServers();
                for (int i = 0; i < servers.length && i < 2; i++) {
                    try {
                        flow.channel.send(frame.duplicate(), new InetSocketAddress(servers[i], port));
                    } catch (IOException ignored) {
                    }
                }
            } else {
                ip = relay.upstream.map(ip);
                relay.check(ip);
                flow.channel.send(frame, new InetSocketAddress(ip, port));
            }
        } catch (IOException ignored) {
            // UDP makes no promises; a lost packet must not end the whole stream.
        } catch (SecurityException ignored) {
        }
    }

    private Flow flow(int id) throws IOException {
        synchronized (flows) {
            Flow f = flows.get(id);
            if (f == null) {
                if (flows.size() >= MAX_FLOWS) {
                    Iterator<Flow> oldest = flows.values().iterator();
                    Relay.close(oldest.next().channel);
                    oldest.remove();
                }
                f = new Flow();
                f.id = id;
                f.channel = DatagramChannel.open();
                f.channel.configureBlocking(false);
                f.channel.socket().bind(new InetSocketAddress(0));
                flows.put(id, f);
                synchronized (joining) {
                    joining.add(f);
                }
                selector.wakeup();
            }
            f.used = System.currentTimeMillis();
            return f;
        }
    }

    private void receive() throws IOException {
        ByteBuffer packet = ByteBuffer.allocate(65535);
        long swept = System.currentTimeMillis();
        while (!done) {
            selector.select(5000);
            synchronized (joining) {
                for (Flow f : joining) {
                    if (f.channel.isOpen()) f.channel.register(selector, SelectionKey.OP_READ, f);
                }
                joining.clear();
            }
            Iterator<SelectionKey> it = selector.selectedKeys().iterator();
            while (it.hasNext()) {
                SelectionKey key = it.next();
                it.remove();
                if (!key.isValid()) continue;
                Flow f = (Flow) key.attachment();
                for (int i = 0; i < 32; i++) {
                    packet.clear();
                    InetSocketAddress from;
                    try {
                        from = (InetSocketAddress) f.channel.receive(packet);
                    } catch (IOException e) {
                        break;
                    }
                    if (from == null) break;
                    packet.flip();
                    f.used = System.currentTimeMillis();
                    emit(f, from, packet);
                }
            }
            long now = System.currentTimeMillis();
            if (now - swept > 10000) {
                swept = now;
                synchronized (flows) {
                    Iterator<Map.Entry<Integer, Flow>> all = flows.entrySet().iterator();
                    while (all.hasNext()) {
                        Flow f = all.next().getValue();
                        if (now - f.used > (f.dns ? 15000 : IDLE_MS)) {
                            Relay.close(f.channel);
                            all.remove();
                        }
                    }
                }
            }
        }
    }

    private void emit(Flow f, InetSocketAddress from, ByteBuffer data) throws IOException {
        byte[] ip = f.dns ? Relay.VIRTUAL_DNS : from.getAddress().getAddress();
        int len = 4 + 1 + ip.length + 2 + data.remaining();
        if (len > 65535) return;
        ByteBuffer frame = ByteBuffer.allocate(2 + len);
        frame.putShort((short) len).putInt(f.id).put((byte) (ip.length == 4 ? 1 : 4)).put(ip)
                .putShort((short) from.getPort()).put(data);
        out.write(frame.array());
        out.flush();
        relay.toComputer.addAndGet(len);
    }
}
