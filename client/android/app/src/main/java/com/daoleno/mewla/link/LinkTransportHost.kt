package com.daoleno.mewla.link

import android.os.Handler
import android.os.Looper
import com.longbridge.nsh.NshView
import java.io.Closeable
import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketTimeoutException
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.Semaphore
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.X509TrustManager

/**
 * Mewla Relay's pinned tunnels (ported from the Expo app's link-transport module): a loopback
 * listener per key whose every connection is bridged to TLS 1.3 at host:port, trusting only a
 * leaf whose SubjectPublicKeyInfo SHA-256 is the pin the computer's QR code carried. A computer paired at a plain LAN
 * or Tailscale address is reached through the same tunnels once its key is known (core/link/addressPin.ts, which
 * says these failures in the address's words).
 * - `link.start {key, host, port, pin, mode}` → `{port, rttMs}`; mode `measure` first does one
 *   pinned handshake and reports its time, and that connection carries the first local one
 *   (`PinnedProxy.spare`); `on-demand` only listens. The same key with the same endpoint returns
 *   the running tunnel. A failed start says which step failed (`dialFailure`).
 * - `link.peek {host, port}` → `{pin}`: the pin of whoever answers TLS 1.3 there, empty when what answers takes none.
 *   It proves nothing by itself and sends nothing: core/link/addressPin.ts has the computer prove the key is its own.
 * - `link.stop {key}`, `link.stopAll`.
 * - `link.events {key}` → `[]`: blocking sockets raise their failure to the caller directly.
 */
class LinkTransportHost(nsh: NshView) {
  private val tunnels = ConcurrentHashMap<String, PinnedProxy>()
  // start() dials and handshakes: never on the thread that delivers host calls.
  private val calls = Executors.newCachedThreadPool { task -> Thread(task, "link-transport-call").apply { isDaemon = true } }
  private val main = Handler(Looper.getMainLooper())

  init {
    nsh.handle("link.start") { data, reply ->
      val input = data as? Map<*, *> ?: return@handle reply.reject("Mewla Relay tunnel input is missing.")
      calls.execute {
        val result = runCatching { start(input) }
        main.post { result.fold({ reply.resolve(it) }, { reply.reject(it.message ?: "Mewla Relay could not start.") }) }
      }
    }
    nsh.handle("link.peek") { data, reply ->
      val input = data as? Map<*, *>
      val host = input?.get("host") as? String ?: ""
      val port = (input?.get("port") as? Number)?.toInt() ?: 0
      if (host.isBlank() || port !in 1..65535) return@handle reply.reject("The address is invalid.")
      calls.execute {
        val result = runCatching { peekPin(host, port) }
        main.post { result.fold({ reply.resolve(mapOf("pin" to it)) }, { reply.reject("$host could not be reached.") }) }
      }
    }
    nsh.handle("link.stop") { data, reply ->
      val key = (data as? Map<*, *>)?.get("key") as? String
      // Out of the map now, so a start for the same key right after never gets the closing tunnel.
      val proxy = key?.let { tunnels.remove(it) }
      if (proxy != null) calls.execute { proxy.close() }
      reply.resolve(null)
    }
    nsh.handle("link.stopAll") { _, reply ->
      val current = tunnels.values.toList()
      tunnels.clear()
      calls.execute { current.forEach { it.close() } }
      reply.resolve(null)
    }
    nsh.handle("link.events") { _, reply -> reply.resolve(emptyList<String>()) }
  }

  private fun start(input: Map<*, *>): Map<String, Int> {
    val key = input["key"] as? String ?: ""
    val host = input["host"] as? String ?: ""
    val port = (input["port"] as? Number)?.toInt() ?: 0
    val pin = input["pin"] as? String ?: ""
    val mode = input["mode"] as? String ?: ""
    require(key.isNotBlank()) { "Mewla Relay tunnel key is required." }
    require(host.isNotBlank() && !host.contains('/') && !host.contains('\u0000')) { "Mewla Relay host is invalid." }
    require(port in 1..65535) { "Mewla Relay port is invalid." }
    require(pin.matches(Regex("^[0-9a-fA-F]{64}$"))) { "Mewla Relay SPKI pin is invalid." }
    require(mode == "measure" || mode == "on-demand") { "Mewla Relay tunnel mode is invalid." }
    tunnels[key]?.let { existing ->
      if (existing.matches(host, port, pin, mode)) return mapOf("port" to existing.localPort, "rttMs" to existing.lastRttMs)
      existing.close()
      tunnels.remove(key, existing)
    }
    val proxy = PinnedProxy(host, port, pin, mode == "measure")
    try {
      proxy.start()
    } catch (error: Throwable) {
      proxy.close()
      throw IllegalStateException(dialFailure(error), error)
    }
    tunnels[key] = proxy
    return mapOf("port" to proxy.localPort, "rttMs" to proxy.lastRttMs)
  }
}

internal class PinnedProxy(
  private val host: String,
  private val port: Int,
  private val pin: String,
  private val measureBeforeListen: Boolean,
) : Closeable {
  private val running = AtomicBoolean(false)
  private val worker = Executors.newCachedThreadPool { task -> Thread(task, "link-transport").apply { isDaemon = true } }
  private val connectionLimit = Semaphore(64)
  private val openSockets = ConcurrentHashMap.newKeySet<Socket>()
  private val sslContext = pinnedSSLContext(pin)
  private lateinit var listener: ServerSocket
  // The connection `measure` handshook, for the first local connection within SPARE_MS. On Mewla Relay a dial is TCP
  // and TLS through the relay plus the computer's own dial back to it, some 5 round trips; the app's socket right after
  // the measure was a second such dial (owner 12-11 on relay: resolve 2 s, then socket 2.2 s, on every return). The
  // computer waits 10 s for the first request on a stream, so an unused one is closed well before.
  private val spare = AtomicReference<SSLSocket?>(null)
  @Volatile private var spareAt = 0L

  var localPort: Int = 0
    private set
  var lastRttMs: Int = 0
    private set

  fun matches(otherHost: String, otherPort: Int, otherPin: String, mode: String): Boolean =
    host == otherHost && port == otherPort && pin.equals(otherPin, ignoreCase = true) &&
      measureBeforeListen == (mode == "measure") && running.get()

  fun start() {
    if (measureBeforeListen) {
      val startedAt = System.nanoTime()
      val measured = try {
        createRemoteSocket()
      } catch (error: Throwable) {
        throw DialFailed(connected = false, error)
      }
      try {
        measured.startHandshake()
      } catch (error: Throwable) {
        closeQuietly(measured)
        throw DialFailed(connected = true, error)
      }
      lastRttMs = maxOf(1, ((System.nanoTime() - startedAt) / 1_000_000L).toInt())
      spareAt = System.nanoTime()
      spare.set(measured)
    }
    listener = ServerSocket()
    listener.reuseAddress = true
    listener.bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), 0), 64)
    localPort = listener.localPort
    running.set(true)
    worker.execute { acceptLoop() }
    if (spare.get() != null) worker.execute { expireSpare() }
  }

  /** The measured connection while it is fresh, once; null after that. */
  private fun takeSpare(): SSLSocket? {
    val socket = spare.getAndSet(null) ?: return null
    if (System.nanoTime() - spareAt <= SPARE_MS * 1_000_000L && !socket.isClosed) return socket
    closeQuietly(socket)
    return null
  }

  private fun expireSpare() {
    try {
      Thread.sleep(SPARE_MS)
    } catch (_: InterruptedException) {
      Thread.currentThread().interrupt()
    }
    spare.getAndSet(null)?.let(::closeQuietly)
  }

  private fun acceptLoop() {
    while (running.get()) {
      val local = try {
        listener.accept()
      } catch (_: Throwable) {
        close()
        break
      }
      if (!connectionLimit.tryAcquire()) {
        closeQuietly(local)
        continue
      }
      openSockets.add(local)
      try {
        worker.execute {
          try {
            bridge(local)
          } catch (_: IOException) {
            // A failed or cancelled connection must not kill the app.
          } catch (_: RejectedExecutionException) {
            // close() can stop the pool while this owner starts its pumps.
          } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
          } finally {
            openSockets.remove(local)
            closeQuietly(local)
            connectionLimit.release()
          }
        }
      } catch (_: RejectedExecutionException) {
        openSockets.remove(local)
        closeQuietly(local)
        connectionLimit.release()
      }
    }
  }

  private fun bridge(local: Socket) {
    val measured = takeSpare()
    val remote = measured ?: createRemoteSocket()
    openSockets.add(remote)
    try {
      if (measured == null) remote.startHandshake()
      remote.soTimeout = 0
      val done = CountDownLatch(2)
      worker.execute { pumpSocket(local, remote, done) }
      worker.execute { pumpSocket(remote, local, done) }
      done.await()
    } finally {
      openSockets.remove(remote)
      closeQuietly(remote)
    }
  }

  private fun createRemoteSocket(): SSLSocket = dialTLS(sslContext, host, port, 15_000)

  override fun close() {
    if (!running.getAndSet(false) && !::listener.isInitialized) {
      spare.getAndSet(null)?.let(::closeQuietly)
      worker.shutdownNow()
      return
    }
    spare.getAndSet(null)?.let(::closeQuietly)
    if (::listener.isInitialized) closeQuietly(listener)
    openSockets.forEach(::closeQuietly)
    openSockets.clear()
    worker.shutdownNow()
  }
}

/** The pin of the certificate [host] answers TLS 1.3 with; empty when it takes the connection and no TLS. Throws when nothing answers. */
internal fun peekPin(host: String, port: Int): String {
  var seen = ""
  val trust = object : X509TrustManager {
    override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) = throw CertificateException("Client certificates are unsupported.")
    // Looked at, never trusted: the handshake ends here and nothing is sent.
    override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
      val leaf = chain.firstOrNull() ?: throw CertificateException("no certificate")
      seen = MessageDigest.getInstance("SHA-256").digest(leaf.publicKey.encoded).joinToString("") { "%02x".format(it) }
      throw CertificateException("only looked at")
    }
  }
  val context = SSLContext.getInstance("TLSv1.3").apply { init(null, arrayOf(trust), SecureRandom()) }
  val socket = dialTLS(context, host, port, 5_000)
  try {
    socket.startHandshake()
  } catch (_: IOException) {
    // The look itself, or no TLS there: `seen` says which.
  } finally {
    closeQuietly(socket)
  }
  return seen
}

/** A TCP connection to host:port, ready for a TLS 1.3 handshake under the server name the computer's certificate answers. */
private fun dialTLS(context: SSLContext, host: String, port: Int, handshakeMs: Int): SSLSocket {
  val plain = Socket()
  try {
    plain.tcpNoDelay = true
    plain.keepAlive = true
    plain.connect(InetSocketAddress(host, port), 5_000)
    val socket = context.socketFactory.createSocket(plain, pinnedServerName(host), port, true) as SSLSocket
    socket.enabledProtocols = arrayOf("TLSv1.3")
    val parameters = socket.sslParameters
    parameters.serverNames = listOf(SNIHostName(pinnedServerName(host)))
    socket.sslParameters = parameters
    socket.soTimeout = handshakeMs
    return socket
  } catch (error: Throwable) {
    closeQuietly(plain)
    throw error
  }
}

private const val SPARE_MS = 5_000L

/**
 * What a failed dial says, by the step that failed, for core/link/pinnedTransport.ts: no connection at all (no network,
 * or the app's network held in the background) is the relay not reached; a certificate that is not the pin says so; a
 * relay that took the connection and closed it before the computer's TLS answered has no computer behind it.
 */
internal fun dialFailure(error: Throwable): String {
  var cause: Throwable? = error
  while (cause != null) {
    if (cause is CertificateException) return "Mewla Relay transport certificate pin mismatch."
    cause = cause.cause
  }
  if (error !is DialFailed) return "Mewla Relay could not be reached."
  val closedByRelay = error.connected && error.cause !is SocketTimeoutException
  return if (closedByRelay) "Mewla Relay closed the connection before the computer answered." else "This phone could not connect to Mewla Relay."
}

/** A measure that failed, and whether the TCP connection was up when it did (the TLS handshake failed, not the dial). */
internal class DialFailed(val connected: Boolean, cause: Throwable) : IOException(cause.message, cause)

internal fun pumpSocket(source: Socket, destination: Socket, done: CountDownLatch) {
  try {
    source.getInputStream().copyTo(destination.getOutputStream(), 32 * 1024)
    runCatching { destination.shutdownOutput() }
  } catch (_: IOException) {
    // Wake the other pump as well; a reset cannot leave its owner waiting.
    closeQuietly(source)
    closeQuietly(destination)
  } finally {
    done.countDown()
  }
}

internal fun pinnedSSLContext(pinHex: String): SSLContext {
  val expected = pinHex.lowercase().chunked(2).map { it.toInt(16).toByte() }.toByteArray()
  val trustManager = object : X509TrustManager {
    override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()

    override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) {
      throw CertificateException("Client certificates are unsupported.")
    }

    override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
      val leaf = chain.firstOrNull() ?: throw CertificateException("Mewla Relay peer sent no certificate.")
      val actual = MessageDigest.getInstance("SHA-256").digest(leaf.publicKey.encoded)
      if (!MessageDigest.isEqual(actual, expected)) throw CertificateException("Mewla Relay transport certificate pin mismatch.")
    }
  }
  return SSLContext.getInstance("TLSv1.3").apply { init(null, arrayOf(trustManager), SecureRandom()) }
}

/** An IP literal has no name to send; the computer's Link certificate answers this one. */
internal fun pinnedServerName(host: String): String {
  val literal = host.trim().removePrefix("[").removeSuffix("]")
  return if (':' in literal || literal.matches(Regex("""^\d{1,3}(?:\.\d{1,3}){3}$"""))) "mewla-desktop.invalid" else host
}

private fun closeQuietly(closeable: Closeable) {
  runCatching { closeable.close() }
}
