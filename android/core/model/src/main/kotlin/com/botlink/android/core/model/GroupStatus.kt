package com.botlink.android.core.model

/**
 * Group lifecycle as the server defines it.
 *
 * The wire value is authoritative: the client never derives a status from
 * message activity, it only renders what `GET /api/admin/groups` returned.
 *
 * A value this client version does not know is kept as [Unknown] rather than
 * dropped, so a newer server cannot make a group disappear from the list.
 */
enum class GroupStatus(val wire: String) {
    WaitingForLeader("waiting_for_leader"),
    Running("running"),
    Paused("paused"),
    Completed("completed"),
    Stopped("stopped"),
    Unknown("unknown")
    ;

    companion object {
        /** Never null: an unrecognised wire value becomes [Unknown]. */
        fun fromWire(value: String): GroupStatus = entries.firstOrNull { it.wire == value } ?: Unknown
    }
}
