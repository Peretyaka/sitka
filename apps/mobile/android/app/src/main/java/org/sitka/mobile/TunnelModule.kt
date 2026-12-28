package org.sitka.mobile

import android.app.Activity
import android.content.Intent
import android.net.VpnService
import com.facebook.react.ReactPackage
import com.facebook.react.bridge.BaseActivityEventListener
import com.facebook.react.bridge.NativeModule
import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod
import com.facebook.react.uimanager.ViewManager
import java.util.concurrent.Executors

/** What the interface may ask for: calls of the core and the permission for a VPN. */
class TunnelModule(private val context: ReactApplicationContext) : ReactContextBaseJavaModule(context) {
  private val calls = Executors.newCachedThreadPool() // signing in waits for minutes
  private var asking: Promise? = null

  init {
    context.addActivityEventListener(
        object : BaseActivityEventListener() {
          override fun onActivityResult(activity: Activity, requestCode: Int, resultCode: Int, data: Intent?) {
            if (requestCode != REQUEST) return
            asking?.resolve(resultCode == Activity.RESULT_OK)
            asking = null
          }
        })
  }

  override fun getName() = "Tunnel"

  @ReactMethod
  fun call(name: String, request: String, promise: Promise) {
    calls.execute {
      try {
        promise.resolve(Tunnel.core().call(name, request))
      } catch (e: Exception) {
        promise.reject("failed", e.message ?: e.toString())
      }
    }
  }

  /** Whether the user has already allowed a VPN. If not, the app explains itself first. */
  @ReactMethod
  fun allowed(promise: Promise) = promise.resolve(VpnService.prepare(context) == null)

  /** Resolves to whether this app may create a VPN. Android asks the user once. */
  @ReactMethod
  fun allow(promise: Promise) {
    val question = VpnService.prepare(context) ?: return promise.resolve(true)
    val activity = context.currentActivity ?: return promise.resolve(false)
    asking?.resolve(false)
    asking = promise
    activity.startActivityForResult(question, REQUEST)
  }

  private companion object {
    const val REQUEST = 7301
  }
}

class TunnelPackage : ReactPackage {
  @Deprecated("The replacement needs generated code")
  override fun createNativeModules(context: ReactApplicationContext): List<NativeModule> = listOf(TunnelModule(context))

  override fun createViewManagers(context: ReactApplicationContext): List<ViewManager<*, *>> = emptyList()
}
