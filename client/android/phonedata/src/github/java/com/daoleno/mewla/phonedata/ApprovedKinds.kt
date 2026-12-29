package com.daoleno.mewla.phonedata

/**
 * The kinds Google Play wants to approve first, and files, which are not asked for there: in the GitHub APK alone. There SMS and the call log need no default assistant.
 * [named]: the contacts may be read for the names beside numbers; [since]: when health was connected first.
 */
internal fun approvedKinds(named: () -> Boolean, since: () -> Long?): List<DataKind> =
    listOf(SmsKind(named), CallLogKind(named), HealthKind(since), PhotosKind(), FilesKind())
