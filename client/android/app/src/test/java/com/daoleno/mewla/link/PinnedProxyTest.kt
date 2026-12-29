package com.daoleno.mewla.link

import com.daoleno.mewla.live.WidgetSync
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.BeforeClass
import org.junit.Test
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URL
import java.security.KeyStore
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLServerSocket
import javax.net.ssl.SSLSocket
import kotlin.concurrent.thread

/**
 * The pinned tunnel against a real TLS 1.3 server on loopback: how many connections a measure and the first local
 * connection after it cost the far end, and what a failed measure says.
 */
class PinnedProxyTest {
  private val closers = mutableListOf<AutoCloseable>()

  @After
  fun tearDown() {
    closers.reversed().forEach { runCatching { it.close() } }
  }

  /** A TLS server that counts the connections it accepted and answers each line with "ok <line>". */
  private fun echoServer(): Pair<Int, AtomicInteger> {
    val accepts = AtomicInteger()
    val server = context.serverSocketFactory.createServerSocket(0, 16, InetAddress.getByName("127.0.0.1")) as SSLServerSocket
    server.enabledProtocols = arrayOf("TLSv1.3")
    closers += server
    thread(isDaemon = true) {
      while (!server.isClosed) {
        val client = runCatching { server.accept() as SSLSocket }.getOrNull() ?: break
        accepts.incrementAndGet()
        thread(isDaemon = true) {
          runCatching {
            client.use {
              val reader = it.inputStream.bufferedReader()
              val writer = it.outputStream.bufferedWriter()
              while (true) {
                val line = reader.readLine() ?: break
                writer.write("ok $line\n")
                writer.flush()
              }
            }
          }
        }
      }
    }
    return server.localPort to accepts
  }

  private fun proxy(port: Int, measure: Boolean = true): PinnedProxy =
    PinnedProxy("127.0.0.1", port, pin, measure).also { closers += it }

  private fun ask(localPort: Int, line: String): String =
    Socket("127.0.0.1", localPort).use { socket ->
      socket.soTimeout = 5_000
      socket.outputStream.write("$line\n".toByteArray())
      socket.outputStream.flush()
      socket.inputStream.bufferedReader().readLine()
    }

  @Test
  fun `the measured connection carries the first local connection, so a measure and a socket cost one dial`() {
    val (port, accepts) = echoServer()
    val tunnel = proxy(port)
    tunnel.start()
    assertEquals("ok hello", ask(tunnel.localPort, "hello"))
    assertEquals(1, accepts.get())
    // Only the first: the next local connection dials afresh.
    assertEquals("ok again", ask(tunnel.localPort, "again"))
    assertEquals(2, accepts.get())
  }

  @Test
  fun `an on-demand tunnel dials once per local connection`() {
    val (port, accepts) = echoServer()
    val tunnel = proxy(port, measure = false)
    tunnel.start()
    assertEquals("ok hello", ask(tunnel.localPort, "hello"))
    assertEquals(1, accepts.get())
  }

  @Test
  fun `nothing listening is the relay not reached`() {
    val closed = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).let { val port = it.localPort; it.close(); port }
    assertEquals("This phone could not connect to Mewla Relay.", startFailure(proxy(closed)))
  }

  @Test
  fun `a relay that takes the connection and closes it before the computer answers says so`() {
    val server = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
    closers += server
    thread(isDaemon = true) {
      while (!server.isClosed) runCatching { server.accept().close() }.getOrElse { return@thread }
    }
    assertEquals("Mewla Relay closed the connection before the computer answered.", startFailure(proxy(server.localPort)))
  }

  @Test
  fun `a certificate that is not the pin says so`() {
    val (port, _) = echoServer()
    val other = PinnedProxy("127.0.0.1", port, "00".repeat(32), true).also { closers += it }
    assertEquals("Mewla Relay transport certificate pin mismatch.", startFailure(other))
  }

  @Test
  fun `a look at an address gives the pin of whoever answers TLS, none for plain HTTP, and fails when nothing answers`() {
    val (port, _) = echoServer()
    assertEquals(pin, peekPin("127.0.0.1", port))
    val plain = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
    closers += plain
    thread(isDaemon = true) {
      while (!plain.isClosed) runCatching {
        plain.accept().use { it.inputStream.read(ByteArray(64)); it.outputStream.write("HTTP/1.1 400 Bad Request\r\n\r\n".toByteArray()) }
      }.getOrElse { return@thread }
    }
    assertEquals("", peekPin("127.0.0.1", plain.localPort))
    val closed = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).let { val at = it.localPort; it.close(); at }
    assertThrows(IOException::class.java) { peekPin("127.0.0.1", closed) }
  }

  @Test
  fun `a widget's fetch takes the computer's own certificate at its pin, no other key and no plain address`() {
    val server = context.serverSocketFactory.createServerSocket(0, 16, InetAddress.getByName("127.0.0.1")) as SSLServerSocket
    closers += server
    thread(isDaemon = true) {
      while (!server.isClosed) {
        val client = runCatching { server.accept() as SSLSocket }.getOrNull() ?: break
        runCatching {
          client.use {
            val reader = it.inputStream.bufferedReader()
            while (reader.readLine()?.isNotEmpty() == true) Unit
            it.outputStream.write("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok".toByteArray())
          }
        }
      }
    }
    val open = { scheme: String -> URL("$scheme://127.0.0.1:${server.localPort}/widget/snapshot").openConnection() as HttpURLConnection }
    val right = open("https").also { WidgetSync.pin(it, pin) }
    assertEquals("ok", right.inputStream.bufferedReader().readText())
    val wrong = open("https").also { WidgetSync.pin(it, "00".repeat(32)) }
    assertThrows(IOException::class.java) { wrong.responseCode }
    assertThrows(IOException::class.java) { WidgetSync.pin(open("http"), pin) }
  }

  private fun startFailure(tunnel: PinnedProxy): String {
    try {
      tunnel.start()
    } catch (error: Throwable) {
      return dialFailure(error)
    }
    fail("the tunnel started")
    error("unreachable")
  }

  companion object {
    private lateinit var context: SSLContext
    private lateinit var pin: String

    /** A P-256 key and self-signed certificate from the JDK's keytool, as the computer's transport key is. */
    @BeforeClass
    @JvmStatic
    fun makeKey() {
      val dir = File(System.getProperty("java.io.tmpdir"), "pinned-proxy-test-${System.nanoTime()}").apply { mkdirs() }
      val store = File(dir, "key.p12")
      val keytool = File(System.getProperty("java.home"), "bin/keytool").path
      val process = ProcessBuilder(
        keytool, "-genkeypair", "-alias", "k", "-keyalg", "EC", "-groupname", "secp256r1",
        "-dname", "CN=mewla-desktop.invalid", "-validity", "2", "-storetype", "PKCS12",
        "-keystore", store.path, "-storepass", "secret", "-keypass", "secret",
      ).redirectErrorStream(true).start()
      val output = process.inputStream.bufferedReader().readText()
      assertTrue("keytool failed: $output", process.waitFor() == 0)
      val keys = KeyStore.getInstance("PKCS12").apply { store.inputStream().use { load(it, "secret".toCharArray()) } }
      dir.deleteRecursively()
      val spki = keys.getCertificate("k").publicKey.encoded
      pin = MessageDigest.getInstance("SHA-256").digest(spki).joinToString("") { "%02x".format(it) }
      val managers = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply { init(keys, "secret".toCharArray()) }
      context = SSLContext.getInstance("TLSv1.3").apply { init(managers.keyManagers, null, null) }
    }
  }
}
