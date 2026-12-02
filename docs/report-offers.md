# Owner report offers

Report offers extend the private draft described in [error reports](error-reports.md).
Only the instance owner receives them. A failed thread's number and chat link
are private notice context, never part of the issue draft or prefilled URL.
Opening or filing the issue remains the owner's explicit choice.

The implementation belongs to the shared chat front end. Drivers render the
notice and its issue link; they do not select report contents, recipients or
deduplication policy. An instance can disable offers without disabling the
offline `hataori report` command.
