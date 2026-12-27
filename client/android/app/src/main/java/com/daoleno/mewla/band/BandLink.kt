package com.daoleno.mewla.band

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.Binder
import android.os.Bundle
import android.os.IBinder
import android.os.Parcel
import android.util.Log

/** Xiaomi's phone app said no: the status it answers with, or one of ours. */
internal class BandProblem(val code: Int, message: String) : Exception(message) {
  companion object {
    const val AWAY = -4
    const val NOT_THERE = -5
    const val SIGNATURE = -6
    const val PERMISSION = -7
    const val NO_APP = -8

    /** Xiaomi's app cannot be reached, went away, or never answered. */
    const val UNREACHABLE = -100
  }
}

/**
 * Our own connection to Xiaomi's phone app (Mi Fitness, 小米运动健康): Android's Binder and nothing else. What is on the wire and what
 * each fact rests on: client/band/README.md. Answers come on Binder's threads; a call answers once, or never: the caller keeps the time.
 */
internal class BandLink(private val app: Context, private val lost: () -> Unit) {
  private val waiting = ArrayList<Pair<(IBinder) -> Unit, (Exception) -> Unit>>()
  private var service: IBinder? = null
  private var connection: ServiceConnection? = null
  private val here = answer("IServiceConnectedListener", { _, _ -> }, {})

  /** Held here: Xiaomi's app calls it for as long as it lives. */
  private var listener: Binder? = null

  fun nodes(ok: (List<String>) -> Unit, fail: (Exception) -> Unit) = call(NODES, "node.INodeCallback", {}, { which, data ->
    if (which != 1) return@call fail(status(data))
    val ids = ArrayList<String>()
    repeat(data.readInt()) {
      if (data.readInt() == 0) return@repeat
      data.readString()?.let(ids::add)
      data.readString() // its name
    }
    ok(ids)
  }, fail)

  fun hasApp(node: String, ok: (Boolean) -> Unit, fail: (Exception) -> Unit) =
    call(INSTALLED, "node.IWearAppInstalledCallback", { it.writeString(node) }, yes(ok, fail), fail)

  fun allowed(node: String, ok: (Boolean) -> Unit, fail: (Exception) -> Unit) = call(CHECK, "auth.IPermissionCheckCallback", {
    it.writeString(node)
    it.writeInt(1)
    it.writeString(MANAGE)
  }, yes(ok, fail), fail)

  /** Xiaomi's app asks the person. */
  fun ask(node: String, ok: (Boolean) -> Unit, fail: (Exception) -> Unit) = call(REQUEST, "auth.IPermissionCallback", {
    it.writeString(node)
    it.writeInt(1) // a list of one
    it.writeInt(1)
    it.writeString(MANAGE)
  }, { which, data -> if (which == 1) ok(data.readInt() > 0) else fail(status(data)) }, fail)

  /** [ASLEEP] or [WORN]. */
  fun state(node: String, item: Int, ok: (Boolean) -> Unit, fail: (Exception) -> Unit) = call(QUERY, "node.IDataCallback", {
    it.writeString(node)
    it.writeInt(1)
    it.writeInt(item)
  }, { which, data ->
    if (which != 1) return@call fail(status(data))
    if (data.readInt() != 0) data.readInt() // the item, said back
    val values: Bundle? = if (data.readInt() != 0) data.readBundle(null) else null
    ok(values?.getBoolean(if (item == ASLEEP) "sleep_status" else "wearing_status") == true)
  }, fail)

  fun listen(node: String, heard: (ByteArray) -> Unit, ok: () -> Unit, fail: (Exception) -> Unit) {
    val mine = answer("message.IMessageListener", { which, data ->
      data.readString() // the node
      val bytes = data.createByteArray()
      if (which == 1 && bytes != null) heard(bytes)
    }, {})
    listener = mine
    call(LISTEN, "message.IMessageCallback", {
      it.writeString(node)
      it.writeStrongBinder(mine)
    }, done(ok, fail), fail)
  }

  fun launch(node: String, page: String, ok: () -> Unit, fail: (Exception) -> Unit) = call(LAUNCH, "node.IWearAppLaunchedCallback", {
    it.writeString(node)
    it.writeString(page)
  }, done(ok, fail), fail)

  fun send(node: String, bytes: ByteArray, ok: () -> Unit, fail: (Exception) -> Unit) = call(SEND, "message.IMessageCallback", {
    it.writeString(node)
    it.writeByteArray(bytes)
  }, done(ok, fail), fail)

  /** The switch is off: nothing of Xiaomi's app is held any more. */
  fun close() {
    val old = synchronized(this) { connection.also { connection = null; service = null } }
    old?.let(::unbind)
    drop("closed")
  }

  // --- the wire

  /** One call: the fields, then who is to be told. The answer comes later, on that Binder. */
  private fun call(code: Int, callback: String, fields: (Parcel) -> Unit, answered: (Int, Parcel) -> Unit, fail: (Exception) -> Unit) = connected({ to ->
    val out = Parcel.obtain()
    val back = Parcel.obtain()
    try {
      out.writeInterfaceToken(SERVICE)
      fields(out)
      out.writeStrongBinder(answer(callback, answered, fail))
      if (!to.transact(code, out, back, 0)) throw BandProblem(BandProblem.UNREACHABLE, "call $code is not known")
      back.readException()
    } catch (e: android.os.RemoteException) {
      fail(BandProblem(BandProblem.UNREACHABLE, "went away"))
    } catch (e: Exception) {
      fail(e)
    } finally {
      back.recycle()
      out.recycle()
    }
  }, fail)

  private fun answer(name: String, answered: (Int, Parcel) -> Unit, fail: (Exception) -> Unit): Binder = object : Binder() {
    override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
      if (code != 1 && code != 2) return super.onTransact(code, data, reply, flags)
      data.enforceInterface(X + name)
      try {
        answered(code, data)
      } catch (e: RuntimeException) {
        fail(e)
      }
      reply?.writeNoException()
      return true
    }
  }.apply { attachInterface(null, X + name) }

  private fun yes(ok: (Boolean) -> Unit, fail: (Exception) -> Unit) = { which: Int, data: Parcel -> if (which == 1) ok(data.readInt() != 0) else fail(status(data)) }

  private fun done(ok: () -> Unit, fail: (Exception) -> Unit) = { _: Int, data: Parcel -> status(data).let { if (it.code == 0) ok() else fail(it) } }

  private fun status(data: Parcel): BandProblem {
    val code = if (data.readInt() != 0) data.readInt() else BandProblem.UNREACHABLE
    return BandProblem(code, "status $code")
  }

  // --- the service of Xiaomi's app, bound at the first call and kept while the switch is on and this process lives

  private fun connected(then: (IBinder) -> Unit, fail: (Exception) -> Unit) {
    val now = synchronized(this) {
      service?.takeIf { it.isBinderAlive } ?: run {
        waiting += then to fail
        if (connection != null || bind()) return
        null
      }
    }
    if (now != null) then(now) else drop("not reached")
  }

  private fun bind(): Boolean {
    for (name in APPS) {
      val c = object : ServiceConnection {
        override fun onServiceConnected(from: ComponentName, binder: IBinder) {
          val all = synchronized(this@BandLink) {
            if (connection !== this) return
            service = binder
            waiting.toList().also { waiting.clear() }
          }
          all.forEach { it.first(binder) }
          greet(binder)
        }

        override fun onServiceDisconnected(from: ComponentName) = gone(this)
        override fun onBindingDied(from: ComponentName) = gone(this)
        override fun onNullBinding(from: ComponentName) = gone(this)
      }
      val bound = try {
        app.bindService(Intent(ACTION).setPackage(name), c, Context.BIND_AUTO_CREATE)
      } catch (e: SecurityException) {
        false
      }
      if (bound) {
        connection = c
        return true
      }
      unbind(c) // Android wants this after a refusal too
    }
    return false
  }

  /** Said once on every new connection, after the first question, as Xiaomi's own package does; whether anything hangs on it is not known. */
  private fun greet(to: IBinder) {
    val out = Parcel.obtain()
    val back = Parcel.obtain()
    try {
      out.writeInterfaceToken(SERVICE)
      out.writeStrongBinder(here)
      to.transact(HERE, out, back, 0)
      back.readException()
    } catch (e: Exception) {
      Log.w(BandSender.TAG, "greet", e) // the calls after it say what is wrong
    } finally {
      back.recycle()
      out.recycle()
    }
  }

  /** Xiaomi's app stopped: what it knew of us is gone, the next call binds anew. */
  private fun gone(which: ServiceConnection) {
    synchronized(this) {
      if (connection !== which) return
      connection = null
      service = null
    }
    unbind(which)
    lost()
    drop("went away")
  }

  private fun drop(why: String) {
    val all = synchronized(this) { waiting.toList().also { waiting.clear() } }
    all.forEach { it.second(BandProblem(BandProblem.UNREACHABLE, why)) }
  }

  private fun unbind(c: ServiceConnection) {
    try {
      app.unbindService(c)
    } catch (e: IllegalArgumentException) {
      // it was never bound
    }
  }

  companion object {
    const val ASLEEP = 3
    const val WORN = 4

    /** Xiaomi's phone app: China's and the international one (AndroidManifest.xml, queries). */
    val APPS = listOf("com.mi.health", "com.xiaomi.wearable")

    private const val ACTION = "com.xiaomi.wearable.XMS_WEARABLE_SERVICE"
    private const val X = "com.xiaomi.xms.wearable."
    private const val SERVICE = X + "IWearableInterface"

    /** The right to talk to the band's app. */
    private const val MANAGE = "data_manager"
    private const val CHECK = 2
    private const val REQUEST = 4
    private const val NODES = 5
    private const val INSTALLED = 6
    private const val LAUNCH = 7
    private const val QUERY = 8
    private const val SEND = 11
    private const val LISTEN = 12
    private const val HERE = 14
  }
}
