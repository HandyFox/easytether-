package com.reflecttether;

import android.app.Notification;
import android.content.Context;
import android.content.Intent;
import android.net.wifi.p2p.WifiP2pManager;
import android.util.Log;
import java.lang.reflect.Constructor;

/**
 * Calls that exist only on newer Android versions. The app is compiled against Android 6 so that
 * it builds with nothing but Debian and Ubuntu packages, so these go through reflection.
 */
final class Newer {
    static final int BAND_AUTO = 0, BAND_2GHZ = 1;

    private Newer() {}

    /** Android 8+: notifications need a channel. */
    static void useChannel(Context c, Notification.Builder b) {
        try {
            Class<?> type = Class.forName("android.app.NotificationChannel");
            Constructor<?> make = type.getConstructor(String.class, CharSequence.class, int.class);
            Object channel = make.newInstance("share", "Sharing", 2 /* low: no sound */);
            Object manager = c.getSystemService(Context.NOTIFICATION_SERVICE);
            manager.getClass().getMethod("createNotificationChannel", type).invoke(manager, channel);
            Notification.Builder.class.getMethod("setChannelId", String.class).invoke(b, "share");
        } catch (ReflectiveOperationException e) {
            Log.w(ShareService.TAG, "notification channel: " + e);
        }
    }

    /** Android 8+: services started for the foreground use a different call. */
    static void startForegroundService(Context c, Intent i) {
        try {
            Context.class.getMethod("startForegroundService", Intent.class).invoke(c, i);
        } catch (ReflectiveOperationException e) {
            c.startService(i);
        }
    }

    /** Android 10+: a Wi-Fi Direct network whose name and password we choose and keep. */
    static boolean createGroup(WifiP2pManager m, WifiP2pManager.Channel ch, String ssid, String pass, int band,
            WifiP2pManager.ActionListener done) {
        try {
            Class<?> config = Class.forName("android.net.wifi.p2p.WifiP2pConfig");
            Class<?> builder = Class.forName("android.net.wifi.p2p.WifiP2pConfig$Builder");
            Object b = builder.getConstructor().newInstance();
            builder.getMethod("setNetworkName", String.class).invoke(b, ssid);
            builder.getMethod("setPassphrase", String.class).invoke(b, pass);
            builder.getMethod("setGroupOperatingBand", int.class).invoke(b, band);
            Object built = builder.getMethod("build").invoke(b);
            WifiP2pManager.class.getMethod("createGroup", WifiP2pManager.Channel.class, config,
                    WifiP2pManager.ActionListener.class).invoke(m, ch, built, done);
            return true;
        } catch (ReflectiveOperationException e) {
            Log.w(ShareService.TAG, "named group: " + e + " / " + e.getCause());
            return false;
        }
    }
}
