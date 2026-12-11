import { useMutation, useQueryClient } from '@tanstack/react-query';

import { logout } from './api';

/** Signs out and drops everything cached for the account. */
export function useSignOut() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: logout,
    onSuccess: () => {
      queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' });
      queryClient.setQueryData(['session'], null);
    },
  });
}
