package com.botlink.android.core.model

/**
 * A group as it appears on the list screen.
 *
 * [turnSeq] can be one above [maxTurns] once a session completes, so the view
 * clamps it with [displayedTurn] instead of printing a counter that never
 * terminates.
 */
data class GroupSummary(
    val id: String,
    val name: String,
    val status: GroupStatus,
    val turnMode: TurnMode,
    val turnSeq: Int,
    val maxTurns: Int,
    val memberCount: Int,
    val onlineCount: Int,
    val lastActivityEpochMillis: Long? = null,
    val isStale: Boolean = false
) {
    val displayedTurn: Int
        get() = turnSeq.coerceIn(0, maxTurns.coerceAtLeast(0))
}

/** A group with its members, for the header and the info sheet. */
data class Group(
    val id: String,
    val name: String,
    val status: GroupStatus,
    val turnMode: TurnMode,
    val turnSeq: Int,
    val maxTurns: Int,
    val currentSpeakerId: String? = null,
    val members: List<Member> = emptyList()
) {
    val displayedTurn: Int
        get() = turnSeq.coerceIn(0, maxTurns.coerceAtLeast(0))
}

/**
 * A group member. `accentIndex` is a presentation-only value derived from the
 * member's position; it maps to one of the ten bot accent colours.
 */
data class Member(val id: String, val name: String, val accentIndex: Int, val isOnline: Boolean)

/** One transcript entry, bot or system. */
data class Message(
    val id: Long,
    val groupId: String,
    val senderId: String,
    val senderName: String,
    val body: String,
    val createdAtEpochMillis: Long,
    val kind: MessageKind
)

enum class MessageKind {
    Bot,
    Leader,
    SystemEvent
}
