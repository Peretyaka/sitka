package org.sitka.mobile

import android.app.Application
import android.content.Intent
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.util.Log
import java.util.concurrent.CompletableFuture
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import org.sitka.core.mobile.Core
import org.sitka.core.mobile.Host
import org.sitka.core.mobile.Mobile

/** The Go core of this process. It outlives both the window and the VPN service. */
object Tunnel : Host {
  private lateinit var app: Application
  private var core: Core? = null
  private var nameservers = ""
  @Volatile private var service = CompletableFuture<TunnelService>()
  private val guard = VpnService()
  private val background = Executors.newSingleThreadExecutor()

  fun init(application: Application) {
    app = application
    val request =
        NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
    val connectivity = app.getSystemService(ConnectivityManager::class.java)
    val callback =
        object : ConnectivityManager.NetworkCallback() {
          override fun onLinkPropertiesChanged(network: Network, link: LinkProperties) {
            val list = link.dnsServers.mapNotNull { it.hostAddress }.joinToString(" ")
            background.execute { useNameservers(list) }
          }
        }
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
      connectivity.registerBestMatchingNetworkCallback(request, callback, Handler(Looper.getMainLooper()))
    } else {
      connectivity.registerNetworkCallback(request, callback)
    }
  }

  @Synchronized
  private fun useNameservers(list: String) {
    if (list == nameservers) return
    nameservers = list
    core?.setNameservers(list)
  }

  /** Starts the core on first use. It connects networks that were up before. Not for the main thread. */
  @Synchronized
  fun core(): Core =
      core
          ?: Mobile.open(app.filesDir.resolve("core").path, deviceName(), nameservers, BuildConfig.INSECURE, this).also {
            core = it
          }

  private fun deviceName(): String =
      Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME)?.takeIf { it.isNotBlank() } ?: Build.MODEL

  override fun establish(config: String): Long {
    val vpn = Vpn.parse(config)
    if (vpn.addresses.isEmpty()) {
      service.getNow(null)?.finish()
      return -1
    }
    app.startForegroundService(Intent(app, TunnelService::class.java))
    return service.get(10, TimeUnit.SECONDS).establish(vpn).toLong()
  }

  // Works from the moment the user has allowed the VPN, even before the service
  // runs: connections made earlier must not end up in the VPN later.
  override fun protect(fd: Long): Boolean = guard.protect(fd.toInt())

  fun started(it: TunnelService) {
    service.complete(it)
    background.execute {
      try {
        core() // the system may start the service by itself, for example after a reboot
      } catch (e: Exception) {
        Log.e("sitka", "cannot start", e)
      }
    }
  }

  fun stopped() {
    service = CompletableFuture()
  }

  /** The user turned the VPN off in the settings, or another app took it over. */
  fun revoked() {
    background.execute { synchronized(this) { core }?.disconnect() }
  }
}
