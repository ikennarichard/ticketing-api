<script setup lang="ts">
import { computed, ref } from "vue";
import { addUser, bookingsOf, currentUser, holdsOf, notices, users } from "../../state/session";
import HoldRow from "./HoldRow.vue";

const newUser = ref("");

const myHolds = computed(() => holdsOf(currentUser.value));
const myBookings = computed(() => bookingsOf(currentUser.value));
const notice = computed(() => notices.get(currentUser.value));

function submitUser(): void {
  addUser(newUser.value);
  newUser.value = "";
}
</script>

<template>
  <aside>
    <section>
      <div class="users">
        <button
          v-for="user in users"
          :key="user"
          class="link mono"
          :class="{ active: user === currentUser }"
          @click="currentUser = user"
        >
          {{ user }}
        </button>
      </div>
      <form class="add" @submit.prevent="submitUser">
        <input v-model="newUser" class="mono" placeholder="+ user" spellcheck="false" />
      </form>
      <p v-if="notice" class="small mono notice" :class="`tone-${notice.tone}`">{{ notice.text }}</p>
    </section>

    <section v-if="myHolds.length">
      <h2>holds</h2>
      <HoldRow v-for="hold in myHolds" :key="hold.hold_id" :hold="hold" />
    </section>

    <section v-if="myBookings.length">
      <h2>bookings</h2>
      <div v-for="b in myBookings" :key="b.booking_id" class="booking small">
        <span class="mono">{{ b.label }}</span>
        <span class="mono muted" :title="b.booking_id">{{ b.booking_id.slice(0, 8) }}</span>
      </div>
    </section>
  </aside>
</template>

<style scoped>
section + section {
  margin-top: var(--s-6);
}

.users {
  display: flex;
  flex-wrap: wrap;
  gap: var(--s-3);
}

.users .link {
  text-decoration: none;
  color: var(--grey-1);
}

.users .link.active {
  color: var(--ink);
  text-decoration: underline;
}

.add {
  margin-top: var(--s-2);
}

.add input {
  width: 100%;
}

.notice {
  margin: var(--s-3) 0 0;
}

.booking {
  display: flex;
  justify-content: space-between;
  padding: var(--s-1) 0;
  border-bottom: 1px solid var(--rule);
}
</style>
