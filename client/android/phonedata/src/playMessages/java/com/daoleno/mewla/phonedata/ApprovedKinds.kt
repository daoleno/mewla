package com.daoleno.mewla.phonedata

/** SMS and the call log on Google Play: only while Mewla is the phone's default assistant. */
@Suppress("UNUSED_PARAMETER")
internal fun approvedKinds(named: () -> Boolean, since: () -> Long?): List<DataKind> =
    listOf(WhileAssistant(SmsKind(named)), WhileAssistant(CallLogKind(named)))
