package com.example.domain;

import jakarta.persistence.*;
import lombok.Data;

@Entity
@Data
public class User extends BaseEntity {
    @Id
    @GeneratedValue
    private Long id;
    private String email;
    private String nickname;

    @PrePersist
    void prePersist() {}

    public String describe() { // dead
        return email;
    }
}
