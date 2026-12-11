package com.daoleno.mewla.appupdate

import java.io.File
import java.io.FileOutputStream
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest

/** One release APK the signed release manifest vouches for (the app checked the signature). */
data class UpdateRequest(val url: String, val fileName: String, val sha256: String, val size: Long)

/** An open HTTP response: its status, headers and body. */
interface UpdateSource {
  val status: Int
  val body: InputStream
  /** A response header, or null. */
  fun header(name: String): String?
  /** Stops it from any thread: a read in progress fails. */
  fun close()
}

/**
 * Downloads the release APK into [dir] (the app's cache) and keeps it only when its size and SHA-256
 * match the request. A verified file from before is reused; any other file there is removed, since an
 * older download is never needed again. A download that was cut (the link dropped, a read stalled for
 * [READ_TIMEOUT_MS], the person cancelled) leaves its `.part` file, and the next call asks for the rest
 * with a Range request: on a slow link every attempt moves the file forward. Plain JVM, so the checks run
 * in unit tests.
 */
class UpdateDownloader(
  private val dir: File,
  /** Opens [URL], from byte `offset` on when it is above 0 (a Range request). */
  private val open: (URL, Long) -> UpdateSource = ::httpSource,
  private val clock: () -> Long = System::currentTimeMillis,
  /** A proof build's test channel on this phone's loopback (`adb reverse`): plain HTTP to 127.0.0.1 too. */
  private val loopbackHttp: Boolean = false,
) {
  private val lock = Any()
  private var active: UpdateSource? = null
  private var cancelled = false

  /** Blocks until the file is verified, reporting progress about every 200 ms; throws with what went wrong. */
  fun download(request: UpdateRequest, progress: (received: Long, total: Long) -> Unit): File {
    val url = URL(request.url)
    require(url.protocol == "https" || (loopbackHttp && url.protocol == "http" && url.host == "127.0.0.1")) { "Update URL must use HTTPS." }
    require(APK_NAME.matches(request.fileName)) { "Update file name is invalid." }
    val expected = request.sha256.lowercase()
    require(SHA256_HEX.matches(expected)) { "Update checksum is invalid." }
    require(request.size in 1..MAX_APK_BYTES) { "Update size is invalid." }

    dir.mkdirs()
    val target = File(dir, request.fileName)
    val partial = File(dir, "${request.fileName}.part")
    dir.listFiles()?.forEach { if (it.name != target.name && it.name != partial.name) it.delete() }
    if (target.isFile && target.length() == request.size && sha256(target) == expected) {
      progress(request.size, request.size)
      return target
    }
    target.delete()

    synchronized(lock) {
      check(active == null) { "An update is already downloading." }
      cancelled = false
    }
    // What an earlier attempt left is continued; one that is not a prefix of this file is started again.
    var offset = if (partial.isFile) partial.length() else 0L
    if (offset > request.size) {
      partial.delete()
      offset = 0
    }
    var restarted = false
    while (true) {
      val source = open(url, offset)
      synchronized(lock) {
        if (cancelled) {
          source.close()
          throw IOException("Download was cancelled.")
        }
        active = source
      }
      // Whether this response gives the file's bytes from `offset` on, from 0, or says to start over.
      var keepPartial = true
      try {
        var from = offset
        when {
          source.status == 416 && offset > 0 && !restarted -> {
            partial.delete()
            offset = 0
            restarted = true
            continue
          }
          source.status == 206 && offset > 0 -> {
            val start = Regex("^bytes (\\d+)-").find(source.header("Content-Range").orEmpty())?.groupValues?.get(1)?.toLongOrNull()
            if (start != offset) {
              keepPartial = false
              error("The server resumed from the wrong byte.")
            }
          }
          source.status == 200 -> from = 0
          else -> {
            keepPartial = source.status >= 500
            error("Download failed (HTTP ${source.status}).")
          }
        }
        var received = from
        var lastReport = 0L
        if (from > 0) progress(from, request.size)
        source.body.use { input ->
          FileOutputStream(partial, from > 0).use { output ->
            val buffer = ByteArray(BUFFER_BYTES)
            while (true) {
              val read = input.read(buffer)
              if (read < 0) break
              received += read
              if (received > request.size) {
                keepPartial = false
                error("Download is larger than the release says.")
              }
              output.write(buffer, 0, read)
              val now = clock()
              if (now - lastReport >= PROGRESS_INTERVAL_MS) {
                lastReport = now
                progress(received, request.size)
              }
            }
          }
        }
        // A body that ends early is a cut link: the bytes that came stay for the next attempt.
        check(received == request.size) { "Download stopped early." }
        keepPartial = false // from here the file is checked, and a wrong one is deleted
        check(sha256(partial) == expected) { "Download doesn't match the signed release." }
        check(partial.renameTo(target)) { "Couldn't save the update." }
        progress(received, request.size)
        return target
      } catch (error: Throwable) {
        if (synchronized(lock) { cancelled }) throw IOException("Download was cancelled.", error)
        throw error
      } finally {
        synchronized(lock) { if (active === source) active = null }
        source.close()
        if (!keepPartial) partial.delete()
      }
    }
  }

  /** Stops the download in progress; whether there was one. */
  fun cancel(): Boolean {
    val source = synchronized(lock) {
      cancelled = true
      active.also { active = null }
    }
    source?.close()
    return source != null
  }

  /** A file a finished download left, by the name it answered; throws when it is gone or the name is not one. */
  fun downloaded(fileName: String): File {
    require(APK_NAME.matches(fileName)) { "Update file name is invalid." }
    val file = File(dir, fileName)
    check(file.isFile) { "The downloaded update is gone. Download it again." }
    return file
  }

  companion object {
    const val BUFFER_BYTES = 256 * 1024
    const val PROGRESS_INTERVAL_MS = 200L
    const val MAX_APK_BYTES = 512L shl 20
    val APK_NAME = Regex("^mewla-android-arm64-v[0-9A-Za-z.+-]+\\.apk$")
    val SHA256_HEX = Regex("^[0-9a-f]{64}$")

    fun sha256(file: File): String {
      val digest = MessageDigest.getInstance("SHA-256")
      FileInputStream(file).use { input ->
        val buffer = ByteArray(BUFFER_BYTES)
        while (true) {
          val read = input.read(buffer)
          if (read < 0) break
          digest.update(buffer, 0, read)
        }
      }
      return hex(digest.digest())
    }

    fun hex(bytes: ByteArray): String = bytes.joinToString("") { "%02x".format(it) }
  }
}

private const val CONNECT_TIMEOUT_MS = 30_000
/** A read that waits this long fails: a stalled link ends the attempt, the file stays for the next one. */
private const val READ_TIMEOUT_MS = 60_000

/** GitHub's release download, following its redirect to the file host, from byte [offset] on when above 0. */
fun httpSource(url: URL, offset: Long = 0): UpdateSource {
  val connection = (url.openConnection() as HttpURLConnection).apply {
    connectTimeout = CONNECT_TIMEOUT_MS
    readTimeout = READ_TIMEOUT_MS
    instanceFollowRedirects = true
    useCaches = false
    setRequestProperty("Accept", "application/octet-stream")
    setRequestProperty("User-Agent", "mewla-app-update")
    if (offset > 0) setRequestProperty("Range", "bytes=$offset-")
  }
  return object : UpdateSource {
    override val status: Int get() = connection.responseCode
    override val body: InputStream get() = connection.inputStream
    override fun header(name: String): String? = connection.getHeaderField(name)
    override fun close() = connection.disconnect()
  }
}
