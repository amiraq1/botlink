package com.botlink.android.core.model

/** Who speaks next, as configured on the server. */
enum class TurnMode(val wire: String) {
    AutoRoundRobin("auto_round_robin"),
    LeaderRound("leader_round"),
    Review("review"),
    Parallel("parallel"),
    Unknown("unknown")
    ;

    companion object {
        /** Never null: an unrecognised wire value becomes [Unknown]. */
        fun fromWire(value: String): TurnMode = entries.firstOrNull { it.wire == value } ?: Unknown
    }
}
