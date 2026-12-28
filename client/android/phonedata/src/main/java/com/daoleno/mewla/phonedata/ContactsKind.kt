package com.daoleno.mewla.phonedata

import android.Manifest
import android.content.ContentProviderOperation
import android.content.ContentResolver
import android.content.Context
import android.database.Cursor
import android.net.Uri
import android.provider.ContactsContract
import android.provider.ContactsContract.CommonDataKinds.Email
import android.provider.ContactsContract.CommonDataKinds.Event
import android.provider.ContactsContract.CommonDataKinds.Note
import android.provider.ContactsContract.CommonDataKinds.Organization
import android.provider.ContactsContract.CommonDataKinds.Phone
import android.provider.ContactsContract.CommonDataKinds.StructuredName
import android.provider.ContactsContract.CommonDataKinds.StructuredPostal
import android.provider.ContactsContract.Data
import android.provider.ContactsContract.RawContacts
import android.text.format.DateFormat
import androidx.activity.ComponentActivity
import org.json.JSONArray
import org.json.JSONObject
import java.time.LocalDate
import java.time.MonthDay
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

/** The people saved on the phone. Mirrors daemon/phonedata/records.go contactsTools. */
class ContactsKind : PermissionKind("contacts", "contacts", Manifest.permission.READ_CONTACTS, Manifest.permission.WRITE_CONTACTS) {
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject = when (op) {
        "find" -> find(context, args)
        "save" -> save(screen, args)
        "delete" -> delete(screen, args)
        else -> unknown()
    }

    private fun find(context: Context, args: JSONObject): JSONObject {
        val today = LocalDate.now()
        val found = people(context).filter { it.fits(args.text("query")) }.filter { !args.optBoolean("birthday") || it.nextBirthday(today) != null }
        val sorted = if (args.optBoolean("birthday")) found.sortedBy { it.nextBirthday(today) } else found.sortedBy { it.name.lowercase() }
        return paged("contacts", sorted, args, 30) { it.json(args.optBoolean("full")) }.orWithheld()
    }

    private fun people(context: Context, id: Long? = null): List<Person> {
        val people = LinkedHashMap<Long, Person>()
        val kinds = listOf(Phone.CONTENT_ITEM_TYPE, Email.CONTENT_ITEM_TYPE, Organization.CONTENT_ITEM_TYPE, Event.CONTENT_ITEM_TYPE, StructuredPostal.CONTENT_ITEM_TYPE, Note.CONTENT_ITEM_TYPE, StructuredName.CONTENT_ITEM_TYPE)
        val where = "${Data.MIMETYPE} IN (${kinds.joinToString(",") { "?" }})" + if (id != null) " AND ${Data.CONTACT_ID} = $id" else ""
        context.contentResolver.query(
            Data.CONTENT_URI, arrayOf(Data.CONTACT_ID, Data.DISPLAY_NAME, Data.MIMETYPE, Data.DATA1, Data.DATA2, Data.DATA3, Data.DATA4), where, kinds.toTypedArray(), null,
        ).orRefused().use { c ->
            while (c.moveToNext()) {
                val person = people.getOrPut(c.getLong(0)) { Person(c.getLong(0), c.getString(1).orEmpty()) }
                val value = c.getString(3).orEmpty()
                val type = c.getInt(4)
                val label = c.getString(5)
                when (c.getString(2)) {
                    Phone.CONTENT_ITEM_TYPE -> person.phones.add(value, Phone.getTypeLabel(context.resources, type, label).toString()) { a, b -> sameNumber(a, b) }
                    Email.CONTENT_ITEM_TYPE -> person.emails.add(value, Email.getTypeLabel(context.resources, type, label).toString()) { a, b -> a.equals(b, true) }
                    // The name of the company, and what the person is there.
                    Organization.CONTENT_ITEM_TYPE -> person.company = person.company ?: listOf(value, c.getString(6).orEmpty()).filter { it.isNotBlank() }.joinToString(", ").ifEmpty { null }
                    Event.CONTENT_ITEM_TYPE -> if (type == Event.TYPE_BIRTHDAY) person.birthday = value
                    StructuredPostal.CONTENT_ITEM_TYPE -> person.addresses += value
                    Note.CONTENT_ITEM_TYPE -> if (value.isNotBlank()) person.note = value
                }
            }
        }
        return people.values.toList()
    }

    private fun MutableList<Pair<String, String>>.add(value: String, type: String, same: (String, String) -> Boolean) {
        if (value.isNotBlank() && none { same(it.first, value) }) add(value to type)
    }

    // ---- changing, each time after a yes ---------------------------------------------------------

    private suspend fun save(screen: ComponentActivity?, args: JSONObject): JSONObject {
        val id = args.text("id")?.toLong()
        val person = id?.let { wanted -> screen?.let { people(it, wanted).firstOrNull() ?: gone() } }
        if (id == null && args.text("name") == null) throw Refused(Refused.FAILED, "A new contact needs a name")
        val phones = args.optJSONArray("phones").typed("number")
        val emails = args.optJSONArray("emails").typed("email")
        val where = screen?.let { if (person == null) newHome(it) else rawOf(it, person.id) }
        val locale = Locale.getDefault()
        val monthDay = DateFormat.getBestDateTimePattern(locale, "MMMMd")
        val lines = listOf(
            (if (person == null) "Name" else "Contact") to (person?.name ?: args.text("name").orEmpty()),
            "New name" to (args.text("name").takeIf { person != null }.orEmpty()),
            "Number" to phones.joinToString("\n") { "${it.first} · ${it.second}" },
            "Email" to emails.joinToString("\n") { "${it.first} · ${it.second}" },
            "Company" to replaced(person?.company, args.text("company")),
            "Birthday" to replaced(person?.birthday?.let { birthdayShown(it, locale, monthDay) }, args.text("birthday")?.let { birthdayShown(it, locale, monthDay) }),
            "Note" to replaced(person?.note, args.text("note")),
            "Saved in" to where?.account.orEmpty(),
        )
        if (!agreed(screen, if (person == null) "Add this contact?" else "Change this contact?", lines, if (person == null) "Add" else "Change")) return notDone()
        mayAct(screen!!)
        val ops = ArrayList<ContentProviderOperation>()
        if (person == null) {
            ops += ContentProviderOperation.newInsert(RawContacts.CONTENT_URI).withValue(RawContacts.ACCOUNT_TYPE, where?.type).withValue(RawContacts.ACCOUNT_NAME, where?.name).build()
        }
        fun row(type: String, vararg values: Pair<String, Any?>) {
            val insert = ContentProviderOperation.newInsert(Data.CONTENT_URI).withValue(Data.MIMETYPE, type)
            if (person == null) insert.withValueBackReference(Data.RAW_CONTACT_ID, 0) else insert.withValue(Data.RAW_CONTACT_ID, where!!.raw)
            values.forEach { (column, value) -> insert.withValue(column, value) }
            ops += insert.build()
        }
        /** What there is one of: the old goes first. */
        fun one(type: String, value: String?, vararg values: Pair<String, Any?>, only: String = "") {
            if (value == null) return
            if (person != null) ops += ContentProviderOperation.newDelete(Data.CONTENT_URI).withSelection("${Data.RAW_CONTACT_ID} = ? AND ${Data.MIMETYPE} = ?$only", arrayOf(where!!.raw.toString(), type)).build()
            row(type, *values)
        }
        one(StructuredName.CONTENT_ITEM_TYPE, args.text("name"), StructuredName.DISPLAY_NAME to args.text("name"))
        one(Organization.CONTENT_ITEM_TYPE, args.text("company"), Organization.COMPANY to args.text("company"))
        one(Note.CONTENT_ITEM_TYPE, args.text("note"), Note.NOTE to args.text("note"))
        one(Event.CONTENT_ITEM_TYPE, args.text("birthday"), Event.START_DATE to args.text("birthday"), Event.TYPE to Event.TYPE_BIRTHDAY, only = " AND ${Event.TYPE} = ${Event.TYPE_BIRTHDAY}")
        phones.forEach { (number, type) -> row(Phone.CONTENT_ITEM_TYPE, Phone.NUMBER to number, Phone.TYPE to PHONES.getOrDefault(type, Phone.TYPE_OTHER)) }
        emails.forEach { (email, type) -> row(Email.CONTENT_ITEM_TYPE, Email.ADDRESS to email, Email.TYPE to EMAILS.getOrDefault(type, Email.TYPE_OTHER)) }
        if (ops.isEmpty()) throw Refused(Refused.FAILED, "Nothing to change was given")
        val results = screen.contentResolver.applyBatch(ContactsContract.AUTHORITY, ops)
        val saved = person?.id ?: results.firstOrNull()?.uri?.let { contactOf(screen, it) }
        return JSONObject().put("done", true).put("id", saved?.toString() ?: JSONObject.NULL)
    }

    private suspend fun delete(screen: ComponentActivity?, args: JSONObject): JSONObject {
        val ids = args.getJSONArray("ids").let { list -> (0 until list.length()).map { list.getString(it).toLong() } }.distinct()
        val people = screen?.let { at -> ids.map { people(at, it).firstOrNull() ?: gone() } }.orEmpty()
        val names = people.joinToString("\n") { p -> listOf(p.name, p.phones.firstOrNull()?.first.orEmpty()).filter { it.isNotBlank() }.joinToString(" · ") }
        if (!agreed(screen, if (ids.size == 1) "Delete this contact?" else "Delete ${ids.size} contacts?", listOf("From this phone and its account" to names), "Delete")) return notDone()
        mayAct(screen!!)
        val deleted = ids.sumOf { screen.contentResolver.delete(Uri.withAppendedPath(ContactsContract.Contacts.CONTENT_URI, it.toString()), null, null) }
        return JSONObject().put("done", true).put("deleted", deleted)
    }

    private fun gone(): Nothing = throw Refused(Refused.FAILED, "That contact is not on the phone any more")

    /** Where a row goes: the account, and with a person who is there already, their entry in it. */
    private class Home(val type: String?, val name: String?, val raw: Long = 0) {
        val account get() = name ?: "This phone"
    }

    /** The accounts whose contacts apps may change; WhatsApp's and the like are only shown. */
    private fun writable(): Set<String> = ContentResolver.getSyncAdapterTypes().filter { it.authority == ContactsContract.AUTHORITY && it.supportsUploading() }.map { it.accountType }.toSet()

    private fun entries(context: Context, where: String): List<Home> {
        val changeable = writable()
        val found = mutableListOf<Home>()
        context.contentResolver.query(RawContacts.CONTENT_URI, arrayOf(RawContacts._ID, RawContacts.ACCOUNT_TYPE, RawContacts.ACCOUNT_NAME), "${RawContacts.DELETED} = 0$where", null, null)?.use { c ->
            while (c.moveToNext()) if (c.getString(1) == null || c.getString(1) in changeable) found += Home(c.getString(1), c.getString(2), c.getLong(0))
        }
        return found
    }

    /** A new person goes where most of the others are. */
    private fun newHome(context: Context): Home =
        entries(context, "").groupingBy { it.type to it.name }.eachCount().maxByOrNull { it.value }?.key?.let { (type, name) -> Home(type, name) } ?: Home(null, null)

    private fun rawOf(context: Context, contact: Long): Home =
        entries(context, " AND ${RawContacts.CONTACT_ID} = $contact").firstOrNull() ?: throw Refused(Refused.FAILED, "Another app keeps this contact and does not let it be changed")

    private fun contactOf(context: Context, raw: Uri): Long? =
        context.contentResolver.query(raw, arrayOf(RawContacts.CONTACT_ID), null, null, null)?.use { if (it.moveToFirst()) it.getLong(0) else null }

    private fun JSONArray?.typed(field: String): List<Pair<String, String>> =
        if (this == null) emptyList() else (0 until length()).map { getJSONObject(it).let { item -> item.getString(field) to item.optString("type", "mobile") } }

    private companion object {
        val PHONES = mapOf("mobile" to Phone.TYPE_MOBILE, "home" to Phone.TYPE_HOME, "work" to Phone.TYPE_WORK)
        val EMAILS = mapOf("mobile" to Email.TYPE_MOBILE, "home" to Email.TYPE_HOME, "work" to Email.TYPE_WORK)
    }
}

/** One person of the phone's contacts, whichever accounts they are in. */
/** For the person, in their own way of writing days: 1990-05-17 as May 17, 1990, --05-17 as May 17 ([monthDay] is its pattern). One that is no day stays as it is. */
internal fun birthdayShown(saved: String, locale: Locale, monthDay: String): String = runCatching {
    if (saved.startsWith("--")) DateTimeFormatter.ofPattern(monthDay, locale).format(MonthDay.parse(saved))
    else DateTimeFormatter.ofLocalizedDate(FormatStyle.LONG).withLocale(locale).format(LocalDate.parse(saved))
}.getOrDefault(saved)

class Person(val id: Long, val name: String) {
    val phones = mutableListOf<Pair<String, String>>()
    val emails = mutableListOf<Pair<String, String>>()
    val addresses = mutableListOf<String>()
    var company: String? = null
    var birthday: String? = null
    var note: String? = null

    fun fits(query: String?): Boolean {
        if (query == null) return true
        val number = digits(query)
        if (number != null && phones.any { (phone, _) -> phone.filter(Char::isDigit).contains(number) || sameNumber(phone, query) }) return true
        return saysAll(query, name, company, *emails.map { it.first }.toTypedArray())
    }

    /** The next one from [today] on; saved as 1990-05-17, or --05-17 when the year is not known. */
    fun nextBirthday(today: LocalDate): LocalDate? {
        val (month, day) = Regex("(\\d{2})-(\\d{2})$").find(birthday.orEmpty())?.destructured ?: return null
        // The 29th of February is kept on the 28th in other years.
        fun of(year: Int) = runCatching { LocalDate.of(year, month.toInt(), 1).let { it.withDayOfMonth(day.toInt().coerceAtMost(it.lengthOfMonth())) } }.getOrNull()
        return of(today.year)?.let { if (it < today) of(today.year + 1) else it }
    }

    fun json(full: Boolean): JSONObject = JSONObject().put("id", id.toString()).put("name", name).apply {
        fun list(rows: List<Pair<String, String>>, field: String) = JSONArray(rows.map { (value, type) -> JSONObject().put(field, value).put("type", type) })
        if (phones.isNotEmpty()) put("phones", list(phones, "number"))
        if (emails.isNotEmpty()) put("emails", list(emails, "email"))
        company?.let { put("company", it) }
        birthday?.let { put("birthday", it) }
        if (full && addresses.isNotEmpty()) put("addresses", JSONArray(addresses))
        if (full) note?.let { put("note", it.take(2000)) }
    }
}

/** Names for numbers, from the contacts, while the person has those connected to this computer too. */
class Names(private val context: Context, private val connected: Boolean) {
    private val known = HashMap<String, String?>()

    fun of(number: String): String? = known.getOrPut(number) { saved(number)?.first }

    /**
     * For the line of a question: the name, and the number it is saved with when that is not to the digit this one.
     * Android finds a contact by the last digits, so it may be somebody else's.
     */
    fun beside(number: String): String? = saved(number)?.let { (name, saved) -> if (digits(saved) == digits(number)) name else "$name, saved with $saved" }

    private fun saved(number: String): Pair<String, String>? {
        if (!connected || digits(number) == null) return null
        return runCatching {
            context.contentResolver.query(
                Uri.withAppendedPath(ContactsContract.PhoneLookup.CONTENT_FILTER_URI, Uri.encode(number)), arrayOf(ContactsContract.PhoneLookup.DISPLAY_NAME, ContactsContract.PhoneLookup.NUMBER), null, null, null,
            )?.use { if (it.moveToFirst() && it.getString(0) != null) it.getString(0) to it.getString(1).orEmpty() else null }
        }.getOrNull()
    }

    /** The test for rows of one person, [who] being a number, a sender's own name, or a contact's: whose numbers are looked up once, not each row's name. */
    fun only(who: String): Who = Who(who, if (!connected || digits(who) != null) emptyList() else numbersOf(who))

    private fun numbersOf(who: String): List<String> = runCatching {
        context.contentResolver.query(Phone.CONTENT_URI, arrayOf(Phone.DISPLAY_NAME, Phone.NUMBER), null, null, null)?.use { c ->
            generateSequence { if (c.moveToNext()) c else null }.filter { saysAll(who, it.getString(0)) }.mapNotNull { it.getString(1) }.toList()
        }
    }.getOrNull().orEmpty()
}

/** One person among the rows of a list. [saved]: the numbers they have in the contacts. */
class Who(private val who: String, saved: List<String>) {
    private val byKey = saved.groupBy(::lineKey)
    private val seen = HashMap<String, Boolean>()

    /** [shown]: the name the row itself has. */
    fun isOne(number: String, shown: String? = null): Boolean {
        if (shown != null && digits(who) == null && saysAll(who, shown)) return true
        return seen.getOrPut(number) {
            if (digits(who) != null) sameNumber(who, number)
            else (digits(number) == null && saysAll(who, number)) || byKey[lineKey(number)].orEmpty().any { sameNumber(it, number) }
        }
    }
}

internal fun Cursor?.orRefused(): Cursor = this ?: throw Refused(Refused.FAILED, "The phone's contacts could not be read")
