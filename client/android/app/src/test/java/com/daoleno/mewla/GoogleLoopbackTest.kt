package com.daoleno.mewla

import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.Assert.*
import org.junit.Test

class GoogleLoopbackTest {
  @Test fun onlyTheExpectedReturnFinishesTheSession() {
    val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
    val listener = GoogleLoopback(port, true)
    val received = LinkedBlockingQueue<String>()
    fun send(query: String, host: String = "localhost", ip: String = "127.0.0.1") = Socket(ip, port).use {
      it.soTimeout = 3000
      it.getOutputStream().write("GET /?$query HTTP/1.1\r\nHost: $host:$port\r\n\r\n".toByteArray())
      it.getInputStream().bufferedReader().readText()
    }
    val valid = "state=${listener.state}&code=4%2Ftest-only"
    try {
      listener.start { received.add(it) }
      assertEquals("", send("state=wrong&code=4%2Ftest-only"))
      assertEquals("", send(valid, "example.com"))
      assertEquals("", send("$valid&state=another"))
      assertEquals("", send("$valid&code=other"))
      assertTrue(received.isEmpty())
      val answer = send(valid, ip = "::1")
      assertTrue(answer.contains("Location: mewla://google-finished"))
      assertFalse(answer.contains("test-only"))
      assertFalse(answer.contains(listener.state))
      assertEquals("http://localhost:$port/?$valid", received.poll(2, TimeUnit.SECONDS))
      assertTrue(runCatching { Socket("127.0.0.1", port).close() }.isFailure)
    } finally { listener.close() }
  }
}
