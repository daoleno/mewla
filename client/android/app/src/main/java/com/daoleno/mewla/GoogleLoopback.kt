package com.daoleno.mewla

import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URI
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.concurrent.thread

/** One browser return for the Desktop client on the paired computer. Never listen on a LAN address.
 * Reserve both families before opening localhost so a different app cannot take the other address. */
internal class GoogleLoopback(private val port: Int, private val localhost: Boolean) {
  val state = UUID.randomUUID().toString()
  private val done = AtomicBoolean()
  private val listeners = mutableListOf<ServerSocket>()
  private val threads = mutableListOf<Thread>()

  @Synchronized fun start(onReturn: (String) -> Unit) {
    require(port in 1024..65535 && !done.get())
    try {
      for (address in if (localhost) listOf("127.0.0.1", "::1") else listOf("127.0.0.1")) {
        listeners.add(ServerSocket(port, 4, InetAddress.getByName(address)))
      }
      for (listener in listeners) threads.add(thread(name = "google-loopback", isDaemon = true) {
        while (!done.get()) {
          val socket = try { listener.accept() } catch (_: java.io.IOException) { break }
          socket.use {
            val result = runCatching { readReturn(it) }.getOrNull() ?: return@use
            if (!done.compareAndSet(false, true)) return@use
            // Closing a listener only wakes the thread blocked in accept(); the kernel keeps accepting into
            // the old socket until that thread has left it. Wait for it, so the port is refused before the
            // browser is answered (and before the caller is told).
            closeAndAwaitListeners()
            // Only a fixed signal to dismiss the Auth Tab. No OAuth data on the app link.
            runCatching {
              it.getOutputStream().write(("HTTP/1.1 302 Found\r\nLocation: mewla://google-finished\r\n" +
                "Cache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nContent-Length: 0\r\nConnection: close\r\n\r\n").toByteArray())
            }
            onReturn(result)
          }
        }
      })
    } catch (e: Exception) {
      close()
      throw e
    }
  }

  private fun readReturn(socket: Socket): String? {
    socket.soTimeout = 2500
    val input = socket.getInputStream().buffered()
    val header = StringBuilder()
    while (!header.endsWith("\r\n\r\n")) {
      val next = input.read()
      if (next < 0 || header.length >= 16384) return null
      header.append(next.toChar())
    }
    val lines = header.lines()
    val host = if (localhost) "localhost" else "127.0.0.1"
    if (lines.none { it.equals("Host: $host:$port", ignoreCase = true) }) return null
    val target = Regex("""GET (/\?[^\s#]{1,4000}) HTTP/1\.[01]""").matchEntire(lines.first())?.groupValues?.get(1) ?: return null
    val params = URI(target).rawQuery.split('&')
    if (params.filter { it.startsWith("state=") } != listOf("state=$state")) return null
    if (params.any { it.startsWith("error=") }) return ""
    if (params.count { it.startsWith("code=") } != 1) return null
    return "http://$host:$port$target"
  }

  /** Does not wait: callers on the main thread. */
  fun close() { closeListeners() }

  private fun closeAndAwaitListeners() {
    // A thread that took a connection of its own may be mid-read (2.5 s per read); do not wait past that.
    closeListeners().filter { it !== Thread.currentThread() }.forEach { it.join(3000) }
  }

  @Synchronized private fun closeListeners(): List<Thread> {
    done.set(true)
    listeners.forEach { runCatching { it.close() } }
    listeners.clear()
    return threads.toList().also { threads.clear() }
  }
}
