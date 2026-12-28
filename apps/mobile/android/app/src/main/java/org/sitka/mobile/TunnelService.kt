package org.sitka.mobile

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.system.OsConstants
import java.net.InetAddress
import org.json.JSONArray
import org.json.JSONObject

/** The interface that the core wants, see VPN in core/internal/daemon. */
class Vpn(val addresses: List<String>, val routes: List<String>, val dns: List<String>, val mtu: Int, val block6: Boolean) {
  companion object {
    fun parse(config: String): Vpn {
      val o = JSONObject(config)
      fun list(name: String): List<String> {
        val a = o.optJSONArray(name) ?: JSONArray()
        return List(a.length()) { a.getString(it) }
      }
      return Vpn(list("addresses"), list("routes"), list("dns"), o.getInt("mtu"), o.getBoolean("block6"))
    }
  }
}

class TunnelService : VpnService() {
  override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
      startForeground(1, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED)
    } else {
      startForeground(1, notification())
    }
    Tunnel.started(this)
    return START_STICKY
  }

  private fun notification(): Notification {
    getSystemService(NotificationManager::class.java)
        .createNotificationChannel(NotificationChannel("vpn", "Connection", NotificationManager.IMPORTANCE_LOW))
    val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
    return Notification.Builder(this, "vpn")
        .setSmallIcon(R.drawable.notification)
        .setContentTitle("Networks are connected")
        .setContentIntent(open)
        .setOngoing(true)
        .build()
  }

  /** Replaces the interface and gives its descriptor away. */
  fun establish(vpn: Vpn): Int {
    val b = Builder().setSession("Sitka").setMtu(vpn.mtu)
    for (a in vpn.addresses) b.addAddress(InetAddress.getByName(a), 32)
    for (r in vpn.routes) b.addRoute(InetAddress.getByName(r.substringBefore('/')), r.substringAfter('/').toInt())
    for (d in vpn.dns) b.addDnsServer(InetAddress.getByName(d))
    if (!vpn.block6) b.allowFamily(OsConstants.AF_INET6) // otherwise Android stops all IPv6
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) b.setMetered(false)
    val fd = b.establish() ?: throw IllegalStateException("Android has not allowed this app to create a VPN")
    return fd.detachFd()
  }

  fun finish() {
    Tunnel.stopped()
    stopForeground(STOP_FOREGROUND_REMOVE)
    stopSelf()
  }

  override fun onRevoke() {
    Tunnel.revoked() // ends with finish()
  }
}
