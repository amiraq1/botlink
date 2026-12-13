package com.botlink.android.core.model

/**
 * Group lifecycle as the server defines it.
 *
 * The wire value is authoritative: the client never derives a status from
 * message activity, it only renders what `GET /api/admin/groups` returned.
 */
enum class GroupStatus(val wire: String) {
    WaitingForLeader("waiting_for_leader"),
    Running("running"),
    Paused("paused"),
    Completed("completed"),
    Stopped("stopped")
    ;

    companion object {
        /** Returns null for a value this client version does not know. */
        fun fromWire(value: String): GroupStatus? = entries.firstOrNull { it.wire == value }
    }
}
