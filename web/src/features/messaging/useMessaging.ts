/** Queries and mutations for the agent messaging console. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ackAgentMessage,
  listAgentEndpoints,
  listAgentTopics,
  receiveAgentMessages,
  sendAgentMessage,
  subscribeAgentTopic,
  unsubscribeAgentTopic,
  withdrawAgentEndpoint,
  type AgentEndpoint,
  type AgentMessagePage,
} from "@/lib/api";

export const messagingKeys = {
  all: ["messaging"] as const,
  mailbox: ["messaging", "mailbox"] as const,
  endpoints: ["messaging", "endpoints"] as const,
  topics: ["messaging", "topics"] as const,
};

/**
 * The mailbox holds only unacknowledged messages. Poll it while the console is
 * open: the endpoint is a cheap read and the lease on agent endpoints is short.
 */
export function useMailbox() {
  return useQuery({
    queryKey: messagingKeys.mailbox,
    queryFn: () => receiveAgentMessages({ limit: 100 }),
    refetchInterval: 20_000,
    refetchOnWindowFocus: true,
  });
}

export function useAgentEndpoints() {
  return useQuery({
    queryKey: messagingKeys.endpoints,
    queryFn: () => listAgentEndpoints({ limit: 100 }),
    refetchInterval: 30_000,
  });
}

export function useAgentTopics() {
  return useQuery({
    queryKey: messagingKeys.topics,
    queryFn: () => listAgentTopics(),
  });
}

export function useSendAgentMessage() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: sendAgentMessage,
    onSuccess: () => {
      // A topic send can reach this identity through another subscription, so
      // refresh rather than assume the mailbox is unchanged.
      void queryClient.invalidateQueries({ queryKey: messagingKeys.mailbox });
    },
  });
}

export function useAckAgentMessage() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (messageId: string) => ackAgentMessage(messageId),
    onSuccess: (_ack, messageId) => {
      // Drop it from the mailbox immediately: the server will not return it
      // again, and the page keeps an acknowledged copy for the session.
      queryClient.setQueryData<AgentMessagePage>(messagingKeys.mailbox, (current) =>
        current ? { ...current, messages: current.messages.filter((message) => message.id !== messageId) } : current,
      );
    },
  });
}

export function useSubscribeAgentTopic() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (topic: string) => subscribeAgentTopic(topic),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: messagingKeys.topics });
    },
  });
}

export function useUnsubscribeAgentTopic() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (topic: string) => unsubscribeAgentTopic(topic),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: messagingKeys.topics });
    },
  });
}

export function useWithdrawAgentEndpoint() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (endpointId: string) => withdrawAgentEndpoint(endpointId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: messagingKeys.endpoints });
    },
  });
}

export type AgentEndpointPage = Awaited<ReturnType<typeof listAgentEndpoints>>;
export type { AgentEndpoint };
