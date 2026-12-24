package com.reflecttether.core;

import java.io.BufferedInputStream;
import java.io.Closeable;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.ConnectException;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.NoRouteToHostException;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;

/**
 * Carries traffic between a computer and the phone's internet connection.
 *
 * One port speaks several things, told apart by the first bytes:
 *   SOCKS5 CONNECT      ordinary proxy use, and all TCP from the ReflectTether computer app
 *   SOCKS5 command 0x83 UDP carried inside one TCP stream (see UdpMux)
 *   SOCKS5 command 0x84 phone information, one line of JSON
 *   HTTP proxy          so a device without the computer app can use a manual proxy setting
 */
public final class Relay {
    public static final int PORT = 8228;
    static final int CMD_CONNECT = 0x01, CMD_UDP = 0x83, CMD_INFO = 0x84;
    private static final int MAX_CONNECTIONS = 600;
    private static final int CONNECT_TIMEOUT = 12000;
    private static final int STACK = 128 * 1024;

    /** Address the computer uses for DNS; the phone swaps in its carrier's servers. */
    static final byte[] VIRTUAL_DNS = {(byte) 198, 18, 0, 2};

    public final AtomicLong toComputer = new AtomicLong();
    public final AtomicLong fromComputer = new AtomicLong();
    public final AtomicInteger open = new AtomicInteger();
    final Upstream upstream;

    public Relay(Upstream upstream) {
        this.upstream = upstream;
    }

    /** A connection from the computer, whether it came over Wi-Fi or USB. */
    public interface Peer extends Closeable {
        InputStream in() throws IOException;
        OutputStream out() throws IOException;
        void shutdownOutput() throws IOException;
        void setTimeout(int ms) throws IOException;
    }

    public static Peer peer(final Socket s) throws IOException {
        s.setTcpNoDelay(true);
        s.setKeepAlive(true);
        return new Peer() {
            public InputStream in() throws IOException { return s.getInputStream(); }
            public OutputStream out() throws IOException { return s.getOutputStream(); }
            public void shutdownOutput() throws IOException { s.shutdownOutput(); }
            public void setTimeout(int ms) throws IOException { s.setSoTimeout(ms); }
            public void close() throws IOException { s.close(); }
        };
    }

    /** Serves one connection on its own thread. Returns immediately. */
    public void serve(final Peer peer, final boolean trusted) {
        if (open.incrementAndGet() > MAX_CONNECTIONS) {
            open.decrementAndGet();
            close(peer);
            return;
        }
        Runnable job = new Runnable() {
            public void run() {
                try {
                    handle(peer, trusted);
                } catch (IOException ignored) {
                    // The computer or the site went away. Normal.
                } catch (RuntimeException ignored) {
                    // Malformed request.
                } finally {
                    close(peer);
                    open.decrementAndGet();
                }
            }
        };
        try {
            new Thread(null, job, "rt-conn", STACK).start();
        } catch (OutOfMemoryError e) {
            open.decrementAndGet();
            close(peer);
        }
    }

    private void handle(Peer peer, boolean trusted) throws IOException {
        peer.setTimeout(20000);
        DataInputStream in = new DataInputStream(new BufferedInputStream(peer.in(), 16384));
        int first = in.read();
        if (first < 0) return;
        if (first == 5) socks(peer, in, trusted);
        else http(peer, in, first);
    }

    // ---- SOCKS5 -------------------------------------------------------------------------

    private void socks(Peer peer, DataInputStream in, boolean trusted) throws IOException {
        OutputStream out = peer.out();
        in.readFully(new byte[in.readUnsignedByte()]);
        out.write(new byte[]{5, 0});
        out.flush();
        if (in.readUnsignedByte() != 5) return;
        int cmd = in.readUnsignedByte();
        in.readUnsignedByte();
        String host = null;
        InetAddress ip = null;
        int type = in.readUnsignedByte();
        if (type == 1 || type == 4) {
            byte[] raw = new byte[type == 1 ? 4 : 16];
            in.readFully(raw);
            ip = InetAddress.getByAddress(raw);
        } else if (type == 3) {
            byte[] raw = new byte[in.readUnsignedByte()];
            in.readFully(raw);
            host = new String(raw, "US-ASCII");
        } else {
            reply(out, 8);
            return;
        }
        int port = in.readUnsignedShort();

        if (cmd == CMD_INFO) {
            reply(out, 0);
            out.write((upstream.info(trusted) + "\n").getBytes("UTF-8"));
            out.flush();
            return;
        }
        if (cmd == CMD_UDP) {
            reply(out, 0);
            peer.setTimeout(0);
            new UdpMux(this, in, out).run();
            return;
        }
        if (cmd != CMD_CONNECT) {
            reply(out, 7);
            return;
        }
        Socket remote;
        try {
            remote = connect(host, ip, port);
        } catch (SocketTimeoutException e) {
            reply(out, 4);
            return;
        } catch (UnknownHostException e) {
            reply(out, 4);
            return;
        } catch (NoRouteToHostException e) {
            reply(out, 3);
            return;
        } catch (ConnectException e) {
            reply(out, 5);
            return;
        } catch (SecurityException e) {
            reply(out, 2);
            return;
        } catch (IOException e) {
            reply(out, 1);
            return;
        }
        try {
            reply(out, 0);
            peer.setTimeout(0);
            splice(peer, in, out, remote);
        } finally {
            close(remote);
        }
    }

    private static void reply(OutputStream out, int code) throws IOException {
        out.write(new byte[]{5, (byte) code, 0, 1, 0, 0, 0, 0, 0, 0});
        out.flush();
    }

    /** Opens the outgoing connection, trying each address of the site in turn. */
    private Socket connect(String host, InetAddress ip, int port) throws IOException {
        InetAddress[] targets;
        if (ip != null) targets = new InetAddress[]{resolveVirtual(ip)};
        else targets = InetAddress.getAllByName(host);
        IOException last = new UnknownHostException(host);
        int tries = 0;
        for (InetAddress target : targets) {
            if (++tries > 4) break;
            target = upstream.map(target);
            check(target);
            Socket s = new Socket();
            try {
                s.setTcpNoDelay(true);
                s.setKeepAlive(true);
                s.connect(new InetSocketAddress(target, port), CONNECT_TIMEOUT);
                return s;
            } catch (IOException e) {
                last = e;
                close(s);
            }
        }
        throw last;
    }

    private InetAddress resolveVirtual(InetAddress ip) throws IOException {
        if (!isVirtualDns(ip)) return ip;
        InetAddress[] dns = upstream.dnsServers();
        if (dns.length == 0) throw new NoRouteToHostException("no DNS server");
        return dns[0];
    }

    static boolean isVirtualDns(InetAddress ip) {
        return ip instanceof Inet4Address && java.util.Arrays.equals(ip.getAddress(), VIRTUAL_DNS);
    }

    /** Computers get the internet, not services running on the phone itself. */
    void check(InetAddress a) {
        if (testMode) return;
        if (a.isLoopbackAddress() || a.isAnyLocalAddress() || a.isLinkLocalAddress() || a.isMulticastAddress())
            throw new SecurityException("blocked address");
    }

    /** Set only by the desktop simulator, where the "internet" is a local test server. */
    public boolean testMode;

    private void splice(final Peer peer, final InputStream in, final OutputStream out, final Socket remote)
            throws IOException {
        final InputStream rin = remote.getInputStream();
        Thread down = new Thread(null, new Runnable() {
            public void run() {
                try {
                    pump(rin, out, toComputer);
                    peer.shutdownOutput();
                } catch (IOException e) {
                    close(peer);
                    close(remote);
                }
            }
        }, "rt-down", STACK);
        down.start();
        try {
            pump(in, remote.getOutputStream(), fromComputer);
            remote.shutdownOutput();
        } catch (IOException e) {
            close(remote);
            close(peer);
        }
        try {
            down.join();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    private static void pump(InputStream in, OutputStream out, AtomicLong count) throws IOException {
        byte[] buf = new byte[32768];
        int n;
        while ((n = in.read(buf)) >= 0) {
            out.write(buf, 0, n);
            out.flush();
            count.addAndGet(n);
        }
    }

    // ---- HTTP proxy ---------------------------------------------------------------------

    private void http(Peer peer, DataInputStream in, int first) throws IOException {
        OutputStream out = peer.out();
        String line = (char) first + readLine(in);
        String[] parts = line.split(" ");
        if (parts.length != 3 || !parts[2].startsWith("HTTP/")) return;
        StringBuilder headers = new StringBuilder();
        String h;
        int total = 0;
        while ((h = readLine(in)).length() > 0) {
            total += h.length();
            if (total > 65536) return;
            String lower = h.toLowerCase(java.util.Locale.US);
            if (lower.startsWith("proxy-") || lower.startsWith("connection:") || lower.startsWith("keep-alive:")) continue;
            headers.append(h).append("\r\n");
        }
        boolean tunnel = parts[0].equals("CONNECT");
        String authority;
        String path = "/";
        if (tunnel) {
            authority = parts[1];
        } else if (parts[1].regionMatches(true, 0, "http://", 0, 7)) {
            String rest = parts[1].substring(7);
            int cut = 0;
            while (cut < rest.length() && "/?#".indexOf(rest.charAt(cut)) < 0) cut++;
            authority = rest.substring(0, cut);
            path = rest.substring(cut);
            if (!path.startsWith("/")) path = "/" + path;
        } else {
            page(out, "200 OK", "ReflectTether is running on this phone.");
            return;
        }
        authority = authority.substring(authority.lastIndexOf('@') + 1);
        int colon = authority.lastIndexOf(':');
        int port = tunnel ? 443 : 80;
        String host = authority;
        if (colon > authority.lastIndexOf(']')) {
            port = Integer.parseInt(authority.substring(colon + 1));
            host = authority.substring(0, colon);
        }
        if (host.startsWith("[")) host = host.substring(1, host.length() - 1);

        Socket remote;
        try {
            remote = connect(host, null, port);
        } catch (IOException e) {
            page(out, "502 Bad Gateway", "ReflectTether could not reach that site.");
            return;
        } catch (SecurityException e) {
            page(out, "403 Forbidden", "That address is on the phone itself.");
            return;
        }
        try {
            if (tunnel) {
                out.write("HTTP/1.1 200 Connection established\r\n\r\n".getBytes("US-ASCII"));
                out.flush();
            } else {
                String upgraded = parts[0] + " " + path + " " + parts[2] + "\r\n" + headers + "Connection: close\r\n\r\n";
                remote.getOutputStream().write(upgraded.getBytes("ISO-8859-1"));
            }
            peer.setTimeout(0);
            splice(peer, in, out, remote);
        } finally {
            close(remote);
        }
    }

    private static void page(OutputStream out, String status, String text) throws IOException {
        byte[] body = (text + "\n").getBytes("UTF-8");
        out.write(("HTTP/1.1 " + status + "\r\nContent-Type: text/plain\r\nContent-Length: " + body.length
                + "\r\nConnection: close\r\n\r\n").getBytes("US-ASCII"));
        out.write(body);
        out.flush();
    }

    private static String readLine(InputStream in) throws IOException {
        StringBuilder b = new StringBuilder();
        int c;
        while ((c = in.read()) != '\n') {
            if (c < 0) throw new EOFException();
            if (b.length() > 16384) throw new IOException("line too long");
            if (c != '\r') b.append((char) c);
        }
        return b.toString();
    }

    public static void close(Closeable c) {
        try {
            c.close();
        } catch (IOException ignored) {
        }
    }
}
