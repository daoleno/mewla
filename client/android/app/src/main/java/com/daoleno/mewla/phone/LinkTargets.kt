package com.daoleno.mewla.phone

import com.daoleno.mewla.phone.link.LinkTarget

/** The current computer as the app says it (client/core/phone/link.ts PhoneLinkTarget), or null for none. */
internal fun linkTarget(data: Any?): LinkTarget? {
  val m = data as? Map<*, *> ?: return null
  val serverId = (m["serverId"] as? String)?.takeIf { it.isNotBlank() } ?: return null
  val url = (m["url"] as? String)?.takeIf { it.isNotBlank() } ?: return null
  val daemonId = (m["daemonId"] as? String)?.takeIf { it.isNotBlank() } ?: return null
  // Mewla Relay: the link's own pinned addresses (an app before 11-19 sends neither, and the link rides `url`).
  val pin = (m["pin"] as? String)?.takeIf { it.isNotBlank() }
  val endpoints = (m["endpoints"] as? List<*>)?.mapNotNull { (it as? String)?.takeIf { url -> url.isNotBlank() } }.orEmpty()
  return LinkTarget(serverId, url, daemonId, pin, endpoints)
}
