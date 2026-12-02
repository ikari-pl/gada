--  Top-level umbrella for Gada.Async.Channels — Go-style channels.
--
--  Per ADR-0002 (runtime layering) Gada.Async.Channels is a peer of
--  Gada.Async.Scheduler under the Gada.Async umbrella. Bounded and
--  unbounded variants are separate generic children:
--
--    * Gada.Async.Channels.Bounded   — make(chan T, N), N > 0
--    * Gada.Async.Channels.Unbounded — linked-list backed unbounded
--                                       channel (send never blocks);
--                                       Phase 3 item 5. Note: this is
--                                       NOT Go's `make (chan T)` form
--                                       (which is synchronous
--                                       rendezvous, not unbounded);
--                                       see Channels.Unbounded.ads
--                                       for the divergence rationale.
--
--  Both children depend on Gada.Async.Scheduler for Park / Unpark;
--  blocking Send / Receive route through the same primitives Phase 4
--  I/O and item 6's Select build on. The umbrella holds only what the
--  children share: the exception for Go's closed-channel panics.

package Gada.Async.Channels with Pure is

   --  Raised by Send on a closed channel and by Close on a closed
   --  channel, in every instance of either child (each renames this
   --  one), so Gada.Core.Panic can treat it as the Go run-time panic it
   --  is: recover() stops it, and an unrecovered one reports its
   --  message, which is Go's text (Gada.Core.Process.Send_On_Closed,
   --  Close_Of_Closed).
   Channel_Closed : exception;

end Gada.Async.Channels;
